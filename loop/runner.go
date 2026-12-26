package loop

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"hark/core"
	"hark/events"
	"hark/executor"
	"hark/runner"
	"hark/sessions"
	"hark/turns/append_assistant_text"
	"hark/turns/bind_runtime_session"
	"hark/turns/complete_assistant_message"
	"hark/turns/complete_tool_call"
	"hark/turns/report_context_window"
	"hark/turns/request_tool_call"
)

// Process is a runner's process. Wait returns once it is gone, with an error if it failed.
type Process interface {
	Wait() error
	Kill()
}

// ErrUnknownRunner is for a runner that this server didn't start, or one that is gone.
var ErrUnknownRunner = errors.New("unknown runner, or a wrong secret")

// liveRunner is a runner that this server started, until its process is gone.
type liveRunner struct {
	id      string
	secret  [sha256.Size]byte
	session events.SessionID
	process Process
	orders  orders
	exited  chan struct{}
	// err is why it failed, if it did, once it exited.
	err error

	// Guarded by the manager's mu. on is the runtime session it is on, empty until that is known. groups are the
	// process groups to end if it dies, by the command's ID, or "" for the runtime's.
	on     string
	groups map[string]*executor.Group
	idle   *time.Timer

	// handling is held while a record is handled, so that they are recorded in order.
	handling sync.Mutex
	seq      int64
	gone     bool
}

// orders is an unbounded queue, so that giving an order never waits for the runner.
type orders struct {
	mu      sync.Mutex
	waiting []runner.Order
	signal  chan struct{}
}

func (o *orders) put(order runner.Order) {
	o.mu.Lock()
	o.waiting = append(o.waiting, order)
	o.mu.Unlock()
	select {
	case o.signal <- struct{}{}:
	default:
	}
}

func (o *orders) take() []runner.Order {
	o.mu.Lock()
	defer o.mu.Unlock()
	waiting := o.waiting
	o.waiting = nil
	return waiting
}

func newSecret() string {
	raw := make([]byte, 32)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// launch starts the session's runner, which becomes the one that its turns are given to.
func (m *Manager) launch(id events.SessionID, spec sessionSpec) (*liveRunner, error) {
	start := runner.Start{
		ID:         uuid.NewV7().String(),
		Secret:     newSecret(),
		Socket:     m.cfg.Socket,
		Runtime:    spec.runtime.String(),
		Settings:   m.cfg.Runtimes[spec.runtime],
		Session:    spec.SessionSpec,
		Parent:     parentOf(spec.spawner),
		HarkPath:   m.cfg.HarkPath,
		Middleware: m.cfg.Middleware,
		MaxOutput:  m.cfg.MaxOutput,
		SpillDir:   m.spillDir(id),
		TextFlush:  m.cfg.TextFlush,
	}
	r := &liveRunner{
		id:      start.ID,
		secret:  sha256.Sum256([]byte(start.Secret)),
		session: id,
		orders:  orders{signal: make(chan struct{}, 1)},
		exited:  make(chan struct{}),
		groups:  map[string]*executor.Group{},
	}
	if resume := spec.Resume; !resume.Copy && resume.RuntimeSessionID != noRuntimeSession {
		r.on = resume.RuntimeSessionID
	}
	m.mu.Lock()
	start.Token = m.tokens.issue(id)
	m.runners[r.id] = r
	m.mu.Unlock()
	process, err := m.cfg.Launch(start)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.tokens.drop(start.Token)
		delete(m.runners, r.id)
		return nil, err
	}
	r.process = process
	m.current[id] = r
	m.processes.Go(func() { m.watch(r) })
	return r, nil
}

func parentOf(spawner events.Spawner) string {
	if id, ok := spawner.Session(); ok {
		return id.String()
	}
	return ""
}

// watch waits for the runner's process to be gone. What it leaves running is ended before the next turn can start, or
// two processes of the runtime could be on one runtime session.
func (m *Manager) watch(r *liveRunner) {
	r.err = r.process.Wait()
	if r.err != nil {
		m.cfg.Log.Error("a session's runner failed", "session", r.session, "err", r.err)
	}
	// Its last words may still be on their way into the log, and go before the end of its turn.
	r.handling.Lock()
	r.gone = true
	r.handling.Unlock()
	m.mu.Lock()
	if m.current[r.session] == r {
		delete(m.current, r.session)
	}
	groups := slices.Collect(maps.Values(r.groups))
	m.mu.Unlock()
	executor.KillGroups(groups)
	m.mu.Lock()
	delete(m.runners, r.id)
	m.mu.Unlock()
	close(r.exited)
}

// end tells the runner to stop, and kills it if it doesn't.
func (m *Manager) end(r *liveRunner) {
	r.orders.put(runner.Order{Type: runner.OrderStop})
	time.AfterFunc(m.cfg.StopTimeout, r.process.Kill)
}

// stopRunner stops the session's runner, if any, in the background. It needs mu held.
func (m *Manager) stopRunner(id events.SessionID) {
	r := m.current[id]
	if r == nil {
		return
	}
	delete(m.current, id)
	m.end(r)
}

// startIdle stops the session's runner once it had no turn for the idle timeout. The prompt cache is the provider's, so
// this costs only the next one's start. It needs mu held.
func (m *Manager) startIdle(id events.SessionID) {
	r := m.current[id]
	if r == nil {
		return
	}
	r.idle = time.AfterFunc(m.cfg.IdleTimeout, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.current[id] == r && m.workers[id] == nil {
			m.stopRunner(id)
		}
	})
}

func (m *Manager) runner(id, secret string) (*liveRunner, error) {
	m.mu.Lock()
	r := m.runners[id]
	m.mu.Unlock()
	given := sha256.Sum256([]byte(secret))
	if r == nil || subtle.ConstantTimeCompare(given[:], r.secret[:]) != 1 {
		return nil, ErrUnknownRunner
	}
	return r, nil
}

// Orders sends a runner its orders as they come, until it is gone or ctx ends.
func (m *Manager) Orders(ctx context.Context, id, secret string, send func(runner.Order) error) error {
	r, err := m.runner(id, secret)
	if err != nil {
		return err
	}
	for {
		for _, order := range r.orders.take() {
			if err := send(order); err != nil {
				return err
			}
		}
		select {
		case <-r.orders.signal:
		case <-r.exited:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Record records what a runner tells of. It fails with a runner.Refused or runner.Failed when it can't.
func (m *Manager) Record(ctx context.Context, id, secret string, record runner.Record) error {
	r, err := m.runner(id, secret)
	if err != nil {
		return err
	}
	if record.Type == runner.RecordRateLimits {
		if record.Event != nil {
			if err := m.publishRateLimits(r.session, record.Event.RateLimits); err != nil {
				m.cfg.Log.Warn("reading the rate limits failed", "session", r.session, "turn", record.TurnID, "err", err)
			}
		}
		return nil
	}
	r.handling.Lock()
	defer r.handling.Unlock()
	if r.gone {
		return ErrUnknownRunner
	}
	if record.Seq <= r.seq {
		return nil
	}
	r.seq = record.Seq
	err = m.handle(ctx, r, record)
	switch {
	case err == nil:
		return nil
	case refused(err):
		return runner.Refused{Reason: err.Error()}
	}
	return runner.Failed{Reason: err.Error()}
}

func (m *Manager) handle(ctx context.Context, r *liveRunner, record runner.Record) error {
	if record.Type == runner.RecordProcessStarted {
		m.processStarted(r, record.ToolCallID, record.Group)
		return nil
	}
	turn, err := events.ParseTurnID(record.TurnID)
	if err != nil {
		return err
	}
	switch record.Type {
	case runner.RecordTurnEnded:
		if record.Outcome == nil {
			return errIncomplete
		}
		return m.runnerSays(ctx, r, turn, said{outcome: *record.Outcome})
	case runner.RecordClosed:
		return m.runnerSays(ctx, r, turn, said{closed: true})
	}
	// Outlives the request, so that a runner that dies while it sends its last words still has them recorded.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endTimeout)
	defer cancel()
	err = m.save(ctx, r, turn, record)
	if record.Type == runner.RecordContextWindow && err != nil && !refused(err) {
		m.cfg.Log.Warn("recording the context window failed", "session", r.session, "turn", turn, "err", err)
	}
	return err
}

var errIncomplete = errors.New("the record is incomplete")

// save turns a record into its event.
func (m *Manager) save(ctx context.Context, r *liveRunner, turn events.TurnID, record runner.Record) error {
	store, actor, client := m.cfg.Store, core.SystemActor(), core.NoClient()
	switch record.Type {
	case runner.RecordText:
		message, err := events.ParseMessageID(record.MessageID)
		if err != nil {
			return err
		}
		command, err := append_assistant_text.Parse(r.session, turn, message, record.Text, record.Thinking)
		if err != nil {
			return err
		}
		return append_assistant_text.Handle(ctx, store, actor, client, command)
	case runner.RecordToolRequested:
		if record.Call == nil {
			return errIncomplete
		}
		call := record.Call
		command, err := request_tool_call.Parse(r.session, turn, record.ToolCallID, call.Command, call.Description, call.Env, call.Stdin)
		if err != nil {
			return err
		}
		return request_tool_call.Handle(ctx, store, actor, client, command)
	case runner.RecordToolCompleted:
		if record.Result == nil {
			return errIncomplete
		}
		m.processEnded(r, record.ToolCallID)
		call, err := events.ParseToolCallID(record.ToolCallID)
		if err != nil {
			return err
		}
		command, err := complete_tool_call.Parse(r.session, turn, call, record.Result.ExitCode, record.Result.Stdout, record.Result.Stderr)
		if err != nil {
			return err
		}
		return complete_tool_call.Handle(ctx, store, actor, client, command)
	}
	event := record.Event
	if event == nil {
		return errIncomplete
	}
	switch record.Type {
	case runner.RecordMessageCompleted:
		message, err := events.ParseMessageID(record.MessageID)
		if err != nil {
			return err
		}
		used, err := usage(event.Usage)
		if err != nil {
			return err
		}
		command, err := complete_assistant_message.Parse(r.session, turn, message, event.RuntimeMessageID, event.Model, used, event.StopReason)
		if err != nil {
			return err
		}
		return complete_assistant_message.Handle(ctx, store, actor, client, command)
	case runner.RecordBound:
		m.mu.Lock()
		r.on = event.RuntimeSessionID
		m.mu.Unlock()
		command, err := bind_runtime_session.Parse(r.session, turn, event.RuntimeSessionID, event.Start, cmp.Or(event.CopyOf, noRuntimeSession))
		if err != nil {
			return err
		}
		return bind_runtime_session.Handle(ctx, store, actor, client, command)
	case runner.RecordContextWindow:
		command, err := report_context_window.Parse(r.session, turn, event.Model, event.ContextWindow)
		if err != nil {
			return err
		}
		return report_context_window.Handle(ctx, store, actor, client, command)
	}
	return errors.New("unknown record " + record.Type)
}

// refused is a refusal because the turn closed or the session was killed: nothing new may be recorded then.
func refused(err error) bool {
	return errors.Is(err, errNotItsTurn) ||
		errors.Is(err, append_assistant_text.ErrTurnNotOpen) ||
		errors.Is(err, complete_assistant_message.ErrTurnNotOpen) ||
		errors.Is(err, bind_runtime_session.ErrTurnNotOpen) ||
		errors.Is(err, report_context_window.ErrTurnNotOpen) ||
		errors.Is(err, request_tool_call.ErrTurnNotOpen) ||
		errors.Is(err, complete_tool_call.ErrTurnNotOpen) ||
		errors.As(err, &sessions.ErrKilled{})
}

// said is a runner's last word on a turn: how it ended, or that it takes no more turns, so that another must run it.
type said struct {
	outcome runner.Outcome
	closed  bool
}

var errNotItsTurn = errors.New("the turn is not the runner's")

// runnerSays hands the turn's worker what the runner said, and returns once the worker is done with it: until the end is
// in the log, the runner must not take it as recorded.
func (m *Manager) runnerSays(ctx context.Context, r *liveRunner, turn events.TurnID, s said) error {
	m.mu.Lock()
	w := m.workers[r.session]
	mine := w != nil && w.turn == turn && w.runner == r
	m.mu.Unlock()
	if !mine {
		return errNotItsTurn
	}
	select {
	case w.said <- s:
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.closed {
		return nil
	}
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// processStarted remembers a process group. A command's stays the session's after the command, for what it leaves
// running in the background.
func (m *Manager) processStarted(r *liveRunner, call string, pgid int) {
	group := m.openGroup(r.session, pgid)
	if group == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r.groups[call] = group
	if call != "" {
		m.addGroup(r.session, group)
	}
}

func (m *Manager) processEnded(r *liveRunner, call string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(r.groups, call)
}
