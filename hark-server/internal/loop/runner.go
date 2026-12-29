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

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/processes"
	"github.com/david/hark/hark-server/internal/sessions"
	"github.com/david/hark/hark-server/internal/turns/append_assistant_text"
	"github.com/david/hark/hark-server/internal/turns/bind_runtime_session"
	"github.com/david/hark/hark-server/internal/turns/complete_assistant_message"
	"github.com/david/hark/hark-server/internal/turns/complete_tool_call"
	"github.com/david/hark/hark-server/internal/turns/report_context_window"
	"github.com/david/hark/hark-server/internal/turns/request_tool_call"
)

// Process is a runner's process. Wait returns once it is gone, with an error if it failed.
type Process interface {
	Wait() error
	Kill()
}

// ErrUnknownRunner is for a runner that this server didn't start, or one that is gone.
var ErrUnknownRunner = errors.New("unknown runner, or a wrong secret")

// liveRunner is a runner that this server started, or the last one if it is adopted, until its process is gone.
type liveRunner struct {
	id      string
	secret  [sha256.Size]byte
	session events.SessionID
	process Process
	// adopted is a runner of the last server. It may be of an older version, so it gets no new turn: it finishes the one
	// it has and is then stopped.
	adopted bool
	exited  chan struct{}
	// err is why it failed, if it did, once it exited.
	err error

	// The rest is guarded by the manager's mu. on is the runtime session it is on, empty until that is known. groups are
	// the process groups to end if it dies, by the command's ID, or "" for the runtime's.
	on     string
	groups map[string]*processes.Group
	idle   *time.Timer

	// What it is told, and again whenever it connects: to run order as the turn, unless it has that already, to stop that
	// turn, and to leave. changed is closed, and replaced, when any of it changes.
	turn      string
	order     *protocol.Turn
	stoppedBy *caller
	ending    bool
	changed   chan struct{}
	// connected is closed once it first asked for orders, and has is the turn that it then had.
	connected chan struct{}
	has       string

	// handling is held while a record is handled, so that they are recorded in order.
	handling sync.Mutex
	seq      int64
	gone     bool
}

func newLiveRunner(id string, session events.SessionID) *liveRunner {
	return &liveRunner{
		id:        id,
		session:   session,
		exited:    make(chan struct{}),
		groups:    map[string]*processes.Group{},
		changed:   make(chan struct{}),
		connected: make(chan struct{}),
	}
}

// tell passes on what changed in what the runner is told. It needs the manager's mu held.
func (r *liveRunner) tell() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func newSecret() string {
	raw := make([]byte, 32)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// launch starts the session's runner, which becomes the one that its turns are given to.
func (m *Manager) launch(ctx context.Context, id events.SessionID, spec sessionSpec) (*liveRunner, error) {
	start := protocol.Start{
		Contact:     protocol.Contact{Protocol: protocol.Version, ID: uuid.NewV7().String(), Secret: newSecret(), Socket: m.cfg.Socket},
		Runtime:     spec.runtime.String(),
		ConfigFile:  m.cfg.ConfigFile,
		ConfigDir:   m.cfg.ConfigDir,
		ConfigFiles: m.configFiles(),
		Session:     spec.Session,
		Parent:      parentOf(spec.spawner),
		HarkPath:    m.cfg.HarkPath,
		Middleware:  m.cfg.Middleware,
		MaxOutput:   m.cfg.MaxOutput,
		TimeoutMs:   milliseconds(m.cfg.BashTimeout),
		SpillDir:    m.spillDir(id),
		TextFlushMs: milliseconds(m.cfg.TextFlush),
		PatienceMs:  milliseconds(m.cfg.Patience),
	}
	r := newLiveRunner(start.ID, id)
	r.secret = sha256.Sum256([]byte(start.Secret))
	if resume := spec.Resume; !resume.Copy && resume.RuntimeSessionID != noRuntimeSession {
		r.on = resume.RuntimeSessionID
	}
	m.mu.Lock()
	start.Token = m.tokens.issue(id)
	m.runners[r.id] = r
	m.mu.Unlock()
	process, err := m.cfg.Launch(start, func(process processes.ProcessID) error {
		return m.record(ctx, func(ctx context.Context) error { return m.saveRunner(ctx, r, process, start.Token) }, "recording", "runner", "session", id)
	})
	if err != nil {
		m.forgetRunner(r, start.Token)
	}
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

// milliseconds rounds up, as 0 has a meaning of its own.
func milliseconds(d time.Duration) int64 {
	return int64((d + time.Millisecond - 1) / time.Millisecond)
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
	err := r.process.Wait()
	if m.isLeaving() {
		return
	}
	if r.err = err; err != nil {
		m.cfg.Log.Error("a session's runner failed", "session", r.session, "err", err)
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
	processes.KillGroups(groups)
	m.forgetRunner(r, "")
	m.mu.Lock()
	delete(m.runners, r.id)
	m.mu.Unlock()
	close(r.exited)
}

// end tells the runner to stop, and kills it if it doesn't. It needs mu held.
func (m *Manager) end(r *liveRunner) {
	if r.ending {
		return
	}
	r.ending = true
	r.tell()
	time.AfterFunc(m.cfg.StopTimeout, func() {
		if !m.isLeaving() {
			r.process.Kill()
		}
	})
}

// stopRunner stops the session's runners, if any, in the background. It needs mu held.
func (m *Manager) stopRunner(id events.SessionID) {
	delete(m.current, id)
	for _, r := range m.runners {
		if r.session == id && r.process != nil {
			m.end(r)
		}
	}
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
		if m.current[id] == r && m.workers[id] == nil && !m.isLeaving() {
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

// Orders sends a runner what holds for it, and then what changes, until it is gone or ctx ends. turn is the last turn that
// it was given.
func (m *Manager) Orders(ctx context.Context, id, secret, turn string, send func(protocol.Order) error) error {
	r, err := m.runner(id, secret)
	if err != nil {
		return err
	}
	// Until then nobody knows what the last server's runners are to do.
	select {
	case <-m.recovered:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := send(protocol.Order{Type: protocol.OrderWelcome}); err != nil {
		return err
	}
	interrupted, stopped := "", false
	m.mu.Lock()
	r.has = turn
	select {
	case <-r.connected:
	default:
		close(r.connected)
	}
	for {
		var orders []protocol.Order
		if r.order != nil && turn != r.turn {
			turn = r.turn
			orders = append(orders, protocol.Order{Type: protocol.OrderTurn, Turn: r.order})
		}
		if r.stoppedBy != nil && turn == r.turn && interrupted != turn {
			interrupted = turn
			orders = append(orders, protocol.Order{Type: protocol.OrderInterrupt, TurnID: turn})
		}
		if r.ending && !stopped {
			stopped = true
			orders = append(orders, protocol.Order{Type: protocol.OrderStop})
		}
		changed := r.changed
		m.mu.Unlock()
		for _, order := range orders {
			if err := send(order); err != nil {
				return err
			}
		}
		select {
		case <-changed:
		case <-r.exited:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
		m.mu.Lock()
	}
}

// errAgain is for a record that this server can't deal with any more, though the next one can.
var errAgain = errors.New("the hark server is restarting")

// Record records what a runner tells of. It fails with a protocol.Refused or protocol.Failed when it can't. After any other
// error the runner sends the record again: it isn't recorded, or if it is, this knows it by its number.
func (m *Manager) Record(ctx context.Context, id, secret string, record protocol.Record) error {
	err := m.recordOf(ctx, id, secret, record)
	switch {
	case err == nil:
		return nil
	case refused(err):
		return protocol.Refused{Reason: err.Error()}
	case errors.Is(err, ErrUnknownRunner), errors.Is(err, errAgain), errors.As(err, &core.StorageError{}), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return protocol.Failed{Reason: err.Error()}
}

func (m *Manager) recordOf(ctx context.Context, id, secret string, record protocol.Record) error {
	r, err := m.runner(id, secret)
	if err != nil {
		return err
	}
	if record.Type == protocol.RecordRateLimits {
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
	if err := m.handle(ctx, r, record); err != nil {
		return err
	}
	r.seq = record.Seq
	return nil
}

func (m *Manager) handle(ctx context.Context, r *liveRunner, record protocol.Record) error {
	// Outlives the request, so that a runner that dies while it sends its last words still has them recorded.
	saving, cancel := context.WithTimeout(context.WithoutCancel(ctx), endTimeout)
	defer cancel()
	if record.Type == protocol.RecordProcessStarted {
		return m.processStarted(saving, r, record.ToolCallID, record.Group)
	}
	turn, err := events.ParseTurnID(record.TurnID)
	if err != nil {
		return err
	}
	switch record.Type {
	case protocol.RecordTurnEnded:
		if record.Outcome == nil {
			return errIncomplete
		}
		return m.runnerSays(ctx, r, turn, said{outcome: *record.Outcome, seq: record.Seq})
	case protocol.RecordClosed:
		return m.runnerSays(ctx, r, turn, said{closed: true, seq: record.Seq})
	}
	err = core.ErrConflict
	for errors.Is(err, core.ErrConflict) {
		err = m.save(saving, r, turn, record)
	}
	if record.Type == protocol.RecordContextWindow && err != nil && !refused(err) {
		m.cfg.Log.Warn("recording the context window failed", "session", r.session, "turn", turn, "err", err)
	}
	return err
}

var errIncomplete = errors.New("the record is incomplete")

// save turns a record into its event.
func (m *Manager) save(ctx context.Context, r *liveRunner, turn events.TurnID, record protocol.Record) error {
	var also func(context.Context, *core.Queries) error
	store := m.cfg.Store.With(func(ctx context.Context, q *core.Queries) error {
		if also != nil {
			if err := also(ctx, q); err != nil {
				return err
			}
		}
		return q.SetRunnerSeq(ctx, core.SetRunnerSeqParams{ID: r.id, LastSeq: record.Seq})
	})
	actor, client := core.SystemActor(), core.NoClient()
	switch record.Type {
	case protocol.RecordText:
		message, err := events.ParseMessageID(record.MessageID)
		if err != nil {
			return err
		}
		command, err := append_assistant_text.Parse(r.session, turn, message, record.Text, record.Thinking)
		if err != nil {
			return err
		}
		return append_assistant_text.Handle(ctx, store, actor, client, command)
	case protocol.RecordToolRequested:
		if record.Call == nil {
			return errIncomplete
		}
		call := record.Call
		command, err := request_tool_call.Parse(r.session, turn, record.ToolCallID, call.Command, call.Description, call.Env, call.Stdin)
		if err != nil {
			return err
		}
		return request_tool_call.Handle(ctx, store, actor, client, command)
	case protocol.RecordToolCompleted:
		if record.Result == nil {
			return errIncomplete
		}
		also = m.processEnded(r, record.ToolCallID)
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
	case protocol.RecordMessageCompleted:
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
	case protocol.RecordBound:
		m.mu.Lock()
		r.on = event.RuntimeSessionID
		m.mu.Unlock()
		also = func(ctx context.Context, q *core.Queries) error {
			return q.SetRunnerRuntimeSession(ctx, core.SetRunnerRuntimeSessionParams{ID: r.id, RuntimeSession: event.RuntimeSessionID})
		}
		command, err := bind_runtime_session.Parse(r.session, turn, event.RuntimeSessionID, event.Start, cmp.Or(event.CopyOf, noRuntimeSession))
		if err != nil {
			return err
		}
		return bind_runtime_session.Handle(ctx, store, actor, client, command)
	case protocol.RecordContextWindow:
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
	outcome protocol.Outcome
	closed  bool
	seq     int64
}

var errNotItsTurn = errors.New("the turn is not the runner's")

// runnerSays hands the turn's worker what the runner said, and returns once the worker is done with it: until the end is
// in the log, the runner must not take it as recorded.
func (m *Manager) runnerSays(ctx context.Context, r *liveRunner, turn events.TurnID, s said) error {
	select {
	case <-m.recovered:
	case <-ctx.Done():
		return ctx.Err()
	}
	m.mu.Lock()
	w := m.workers[r.session]
	mine := w != nil && w.turn == turn && w.runner == r
	m.mu.Unlock()
	if !mine && m.isLeaving() {
		return errAgain
	}
	if !mine {
		return errNotItsTurn
	}
	if s.closed {
		// The turn waits for another runner now, also if this server dies before it finds one.
		if err := m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error {
			if err := q.SetRunnerSeq(ctx, core.SetRunnerSeqParams{ID: r.id, LastSeq: s.seq}); err != nil {
				return err
			}
			return q.SetOpenTurnRunner(ctx, core.SetOpenTurnRunnerParams{TurnID: turn.String()})
		}); err != nil {
			return err
		}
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
		return w.unsaved
	case <-ctx.Done():
		return ctx.Err()
	}
}

// processStarted remembers a process group. A command's stays the session's after the command, for what it leaves
// running in the background.
func (m *Manager) processStarted(ctx context.Context, r *liveRunner, call string, pgid int) error {
	group := m.openGroup(r.session, pgid)
	if group == nil {
		return nil
	}
	if err := m.saveGroup(ctx, r, call, group.ID); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r.groups[call] = group
	if call != "" {
		m.addGroup(r.session, processGroup{group, r.id, call})
	}
	return nil
}

// processEnded returns what to write with the command's end.
func (m *Manager) processEnded(r *liveRunner, call string) func(context.Context, *core.Queries) error {
	m.mu.Lock()
	group := r.groups[call]
	delete(r.groups, call)
	m.mu.Unlock()
	if group == nil {
		return nil
	}
	if group.Alive() {
		return func(ctx context.Context, q *core.Queries) error {
			return q.EndProcessGroup(ctx, core.EndProcessGroupParams{RunnerID: r.id, ToolCallID: call})
		}
	}
	return func(ctx context.Context, q *core.Queries) error {
		return q.DeleteProcessGroup(ctx, core.DeleteProcessGroupParams{RunnerID: r.id, ToolCallID: call})
	}
}
