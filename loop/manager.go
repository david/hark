package loop

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
	"uuid"

	"hark/core"
	"hark/events"
	"hark/executor"
	"hark/messages/send_context_changes"
	"hark/runtimes"
	"hark/sessions/end_compaction"
	"hark/turns/end_turn"
)

const (
	endTimeout    = 5 * time.Second
	serverStopped = "the server stopped during the turn"
)

type Config struct {
	Store *core.EventStore
	// Transients gets the events that are never stored.
	Transients *core.Transients
	Runtimes   map[events.RuntimeName]runtimes.Runtime
	NewID      func() uuid.UUID
	Now        func() time.Time
	Log        *slog.Logger

	HarkPath string
	Socket   string
	DataDir  string
	// ConfigFile is the server's hark.toml, whose path a run gets.
	ConfigFile string
	MaxOutput  int64
	Middleware []executor.Entry
	Env        []string
	TextFlush  time.Duration
	Context    send_context_changes.Observer
	// ExitTimeout is how long a turn waits for another process to leave the runtime session it starts from.
	ExitTimeout time.Duration
	// HoldLimit is how long a command may hold its session's next turn.
	HoldLimit time.Duration
}

type Manager struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}

	mu       sync.Mutex
	workers  map[events.SessionID]*worker
	sessions map[events.SessionID]*openSession
	// exiting has a channel for each runtime session whose runtime is closing it, closed once that is done.
	exiting map[string]chan struct{}
	tokens  tokens
	groups  map[events.SessionID][]int
	windows map[events.MessageID]sentFrom
	// compactions holds what stops each running compaction.
	compactions map[events.SessionID]context.CancelFunc
	// runs holds what stops each run that this server started or is ending.
	runs map[events.RunID]context.CancelCauseFunc
}

type worker struct {
	sessionID   events.SessionID
	ctx         context.Context
	cancel      context.CancelFunc
	tools       context.Context
	cancelTools context.CancelFunc
	turn        events.TurnID
	window      core.WindowID
	calls       chan callRequest
	idle        chan struct{}
	stoppedBy   *caller
	turnStarted bool
	running     runtimes.Session

	bashMu     sync.Mutex
	bashClosed bool
	bashCalls  sync.WaitGroup
	idleOnce   sync.Once
}

func (w *worker) enterBash() bool {
	w.bashMu.Lock()
	defer w.bashMu.Unlock()
	if w.bashClosed {
		return false
	}
	w.bashCalls.Add(1)
	return true
}

// finishBash stops the turn taking bash calls, then waits for the running ones, so each records its result before
// the turn ends even when a runtime closes its channel early.
func (w *worker) finishBash() {
	w.idleOnce.Do(func() {
		w.bashMu.Lock()
		w.bashClosed = true
		w.bashMu.Unlock()
		close(w.idle)
	})
	w.bashCalls.Wait()
}

type caller struct {
	actor  core.Actor
	client core.ClientLabel
}

func (m *Manager) stop(w *worker, by caller) {
	m.mu.Lock()
	if w.stoppedBy == nil {
		w.stoppedBy = &by
	}
	m.mu.Unlock()
	w.cancel()
}

func (m *Manager) Interrupt(id events.SessionID, actor core.Actor, client core.ClientLabel) bool {
	m.mu.Lock()
	w := m.workers[id]
	if w != nil && !w.turnStarted {
		w = nil
	}
	var session runtimes.Session
	if w != nil {
		if w.stoppedBy == nil {
			w.stoppedBy = &caller{actor, client}
		}
		session = w.running
	}
	m.mu.Unlock()
	if w == nil {
		return false
	}
	w.cancelTools()
	if session != nil {
		m.interruptRuntime(w, session)
	}
	return true
}

func (m *Manager) interruptRuntime(w *worker, session runtimes.Session) {
	ctx, cancel := context.WithTimeout(m.ctx, endTimeout)
	defer cancel()
	if err := session.Interrupt(ctx); err != nil {
		m.cfg.Log.Error("interrupting a runtime session failed", "session", w.sessionID, "err", err)
	}
}

func (m *Manager) turnRunning(w *worker, session runtimes.Session) {
	m.mu.Lock()
	w.running = session
	stopped := w.stoppedBy != nil
	m.mu.Unlock()
	if stopped {
		m.interruptRuntime(w, session)
	}
}

func (m *Manager) stoppedBy(w *worker) *caller {
	m.mu.Lock()
	defer m.mu.Unlock()
	return w.stoppedBy
}

func (m *Manager) worker(id events.SessionID) *worker {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workers[id]
}

func Start(ctx context.Context, cfg Config) *Manager {
	ctx, cancel := context.WithCancel(ctx)
	if cfg.ExitTimeout == 0 {
		cfg.ExitTimeout = 10 * time.Second
	}
	if cfg.HoldLimit == 0 {
		cfg.HoldLimit = defaultHoldLimit
	}
	m := &Manager{
		cfg:         cfg,
		ctx:         ctx,
		cancel:      cancel,
		wake:        make(chan struct{}, 1),
		workers:     map[events.SessionID]*worker{},
		sessions:    map[events.SessionID]*openSession{},
		exiting:     map[string]chan struct{}{},
		tokens:      tokens{bySum: map[[32]byte]events.SessionID{}},
		groups:      map[events.SessionID][]int{},
		windows:     map[events.MessageID]sentFrom{},
		compactions: map[events.SessionID]context.CancelFunc{},
		runs:        map[events.RunID]context.CancelCauseFunc{},
	}
	m.wg.Go(m.supervise)
	return m
}

func (m *Manager) Stop() {
	m.cancel()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	var groups []int
	for id, pgids := range m.groups {
		groups = append(groups, pgids...)
		delete(m.groups, id)
	}
	killCalls(groups)
	for id, session := range m.sessions {
		if err := session.Close(); err != nil {
			m.cfg.Log.Error("closing a runtime session failed", "session", id, "err", err)
		}
		delete(m.sessions, id)
	}
}

type projection struct {
	pending     int
	openTurn    *events.TurnID
	killedBy    *caller
	archived    bool
	compaction  *compaction
	runs        []*run
	subscribers map[events.SessionID]events.SubscribedEvents
}

type state struct {
	sessions map[events.SessionID]*projection
	notices  map[events.MessageID]notice
}

var watched = core.Query{{Types: []string{
	events.Subscribed{}.Type(),
	events.Unsubscribed{}.Type(),
	events.SessionKilled{}.Type(),
	events.SessionArchived{}.Type(),
	events.SessionUnarchived{}.Type(),
	events.MessageReceived{}.Type(),
	events.TurnStarted{}.Type(),
	events.TurnEnded{}.Type(),
	events.CompactionRequested{}.Type(),
	events.CompactionStarted{}.Type(),
	events.SessionCompacted{}.Type(),
	events.CompactionFailed{}.Type(),
	events.RunRequested{}.Type(),
	events.RunStarted{}.Type(),
	events.RunEnded{}.Type(),
}}}

func (m *Manager) supervise() {
	s := &state{sessions: map[events.SessionID]*projection{}, notices: map[events.MessageID]notice{}}
	var position int64
	recovered := false
	for {
		changed := m.cfg.Store.Changed()
		batch, last, err := m.cfg.Store.Read(m.ctx, watched, position, 0)
		if err == nil {
			err = s.apply(batch)
		}
		if err != nil {
			if m.ctx.Err() != nil {
				return
			}
			m.cfg.Log.Error("the process manager could not read events", "err", err)
			select {
			case <-time.After(time.Second):
				continue
			case <-m.ctx.Done():
				return
			}
		}
		position = last
		if !recovered {
			m.recover(s.sessions)
			recovered = true
		}
		m.deliver(s.notices)
		m.reconcile(s.sessions)
		select {
		case <-changed:
		case <-m.wake:
		case <-m.ctx.Done():
			return
		}
	}
}

func (s *state) apply(batch []core.StoredEvent) error {
	at := func(id events.SessionID) *projection {
		if s.sessions[id] == nil {
			s.sessions[id] = &projection{}
		}
		return s.sessions[id]
	}
	for _, stored := range batch {
		switch stored.Type {
		case events.Subscribed{}.Type():
			e, err := core.Decode[events.Subscribed](stored.Data)
			if err != nil {
				return err
			}
			p := at(e.SessionID)
			if p.subscribers == nil {
				p.subscribers = map[events.SessionID]events.SubscribedEvents{}
			}
			p.subscribers[e.Subscriber] = e.Events
		case events.Unsubscribed{}.Type():
			e, err := core.Decode[events.Unsubscribed](stored.Data)
			if err != nil {
				return err
			}
			delete(at(e.SessionID).subscribers, e.Subscriber)
			s.dropNoticesFrom(e.SessionID, e.Subscriber)
		case events.MessageReceived{}.Type():
			e, err := core.Decode[events.MessageReceived](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).pending++
			s.delivered(e.SessionID, e.MessageID)
		case events.TurnStarted{}.Type():
			e, err := core.Decode[events.TurnStarted](stored.Data)
			if err != nil {
				return err
			}
			p := at(e.SessionID)
			p.pending -= len(e.MessageIDs.IDs())
			p.openTurn = &e.TurnID
		case events.CompactionRequested{}.Type():
			e, err := core.Decode[events.CompactionRequested](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).compaction = &compaction{}
		case events.CompactionStarted{}.Type():
			e, err := core.Decode[events.CompactionStarted](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).compaction = &compaction{started: true}
		case events.SessionCompacted{}.Type():
			e, err := core.Decode[events.SessionCompacted](stored.Data)
			if err != nil {
				return err
			}
			if _, ok := e.Fork.Fork(); ok {
				at(e.SessionID).compaction = nil
			}
		case events.CompactionFailed{}.Type():
			e, err := core.Decode[events.CompactionFailed](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).compaction = nil
		case events.RunRequested{}.Type():
			e, err := core.Decode[events.RunRequested](stored.Data)
			if err != nil {
				return err
			}
			by, _, err := core.ParseMetadata(stored.Metadata)
			if err != nil {
				return err
			}
			r, err := newRun(e, by)
			if err != nil {
				return err
			}
			p := at(e.SessionID)
			p.runs = append(p.runs, r)
		case events.RunStarted{}.Type():
			e, err := core.Decode[events.RunStarted](stored.Data)
			if err != nil {
				return err
			}
			if r := at(e.SessionID).run(e.RunID); r != nil {
				r.started = true
			}
		case events.RunEnded{}.Type():
			e, err := core.Decode[events.RunEnded](stored.Data)
			if err != nil {
				return err
			}
			p := at(e.SessionID)
			p.runs = slices.DeleteFunc(p.runs, func(r *run) bool { return r.id == e.RunID })
		case events.SessionKilled{}.Type():
			e, err := core.Decode[events.SessionKilled](stored.Data)
			if err != nil {
				return err
			}
			actor, client, err := core.ParseMetadata(stored.Metadata)
			if err != nil {
				return err
			}
			at(e.SessionID).killedBy = &caller{actor, client}
			s.dropNotices(e.SessionID)
			if err := s.noticeDue(e.SessionID, stored); err != nil {
				return err
			}
		case events.SessionArchived{}.Type():
			e, err := core.Decode[events.SessionArchived](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).archived = true
			s.dropNotices(e.SessionID)
			if err := s.noticeDue(e.SessionID, stored); err != nil {
				return err
			}
		case events.SessionUnarchived{}.Type():
			e, err := core.Decode[events.SessionUnarchived](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).archived = false
		case events.TurnEnded{}.Type():
			e, err := core.Decode[events.TurnEnded](stored.Data)
			if err != nil {
				return err
			}
			at(e.SessionID).openTurn = nil
			if err := s.noticeDue(e.SessionID, stored); err != nil {
				return err
			}
		}
	}
	return nil
}

// recover ends what the last server left open. Each session's ends are recorded on their own, so a failing database
// holds up only their session: no turn starts in it until the projection has read them.
func (m *Manager) recover(sessions map[events.SessionID]*projection) {
	for id, p := range sessions {
		compacting, turn := p.compaction != nil && p.compaction.started, p.openTurn
		if compacting {
			p.compaction = nil
		}
		if !compacting && turn == nil {
			continue
		}
		m.wg.Go(func() {
			if compacting {
				m.endCompaction(id, end_compaction.Outcome{Error: compactionServerStopped})
			}
			if turn != nil {
				m.endTurn(id, *turn, end_turn.Outcome{
					Reason:     events.TurnFailed,
					Errors:     []string{serverStopped},
					StopReason: events.NoStopReason().String(),
					Usage:      events.NoUsage(),
					Received:   m.answered(id, *turn),
				}, caller{core.SystemActor(), core.NoClient()})
			}
		})
	}
}

// answered says whether the runtime answered in a turn, so that it surely received its messages. In doubt it didn't:
// telling the model something twice is better than losing it.
func (m *Manager) answered(id events.SessionID, turn events.TurnID) bool {
	var answered bool
	err := m.record(m.ctx, func(ctx context.Context) error {
		return core.Load(ctx, m.cfg.Store, core.NewFact(&answered, []core.Tag{turn.Tag()},
			core.On(func(bool, events.AssistantTextAppended) bool { return true }),
			core.On(func(bool, events.AssistantThinkingAppended) bool { return true }),
			core.On(func(bool, events.AssistantMessageCompleted) bool { return true }),
			core.On(func(bool, events.ToolCallRequested) bool { return true }),
		))
	}, "reading", "turn", "session", id, "turn", turn)
	if err != nil {
		m.cfg.Log.Error("reading a cut-off turn failed", "session", id, "turn", turn, "err", err)
	}
	return answered && err == nil
}

func (m *Manager) reconcile(sessions map[events.SessionID]*projection) {
	// Before a killed session's processes are killed, so that a run ends with that as its reason.
	m.reconcileRuns(sessions)
	for id, p := range sessions {
		if p.compaction.waits() && (p.openTurn == nil || p.killedBy != nil || p.archived) {
			p.compaction.started = m.startCompaction(id)
		}
		if p.killedBy != nil {
			m.killed(id, *p.killedBy)
		} else if p.archived {
			m.archived(id)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, p := range sessions {
		if p.killedBy != nil || p.archived || p.openTurn != nil || p.pending <= 0 || p.held() || m.workers[id] != nil {
			continue
		}
		w, err := m.newWorker(id)
		if err != nil {
			m.cfg.Log.Error("starting a turn failed", "session", id, "err", err)
			continue
		}
		m.workers[id] = w
		m.wg.Go(func() {
			defer m.finished(w)
			m.runTurn(w)
		})
	}
}

func (m *Manager) newWorker(id events.SessionID) (*worker, error) {
	turn, err := events.NewTurnID(m.cfg.NewID())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	tools, cancelTools := context.WithCancel(ctx)
	return &worker{
		sessionID:   id,
		ctx:         ctx,
		cancel:      cancel,
		tools:       tools,
		cancelTools: cancelTools,
		turn:        turn,
		calls:       make(chan callRequest),
		idle:        make(chan struct{}),
	}, nil
}

func (m *Manager) killed(id events.SessionID, by caller) {
	m.mu.Lock()
	m.tokens.revoke(id)
	m.forgetWindows(id)
	groups := m.groups[id]
	delete(m.groups, id)
	if len(groups) > 0 {
		m.wg.Go(func() { killCalls(groups) })
	}
	if stop := m.compactions[id]; stop != nil {
		stop()
	}
	w := m.workers[id]
	if w == nil {
		m.closeOpen(id)
	}
	m.mu.Unlock()
	if w != nil {
		m.stop(w, by)
	}
}

// archived revokes the session's token, kills the processes its turns left running and closes its runtime session; the next turn after unarchiving opens a new
// one, with a new token. A worker still finishing its last turn keeps them until it's gone and wakes the next pass.
func (m *Manager) archived(id events.SessionID) {
	m.mu.Lock()
	if m.workers[id] != nil {
		m.mu.Unlock()
		return
	}
	m.tokens.revoke(id)
	groups := m.groups[id]
	delete(m.groups, id)
	if len(groups) > 0 {
		m.wg.Go(func() { killCalls(groups) })
	}
	m.closeOpen(id)
	m.mu.Unlock()
}

func (m *Manager) finished(w *worker) {
	w.cancel()
	m.mu.Lock()
	delete(m.workers, w.sessionID)
	m.mu.Unlock()
	m.wakeUp()
}

func (m *Manager) wakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) reopen(ctx context.Context, id events.SessionID, closed *openSession, turn events.TurnID, number int) (*openSession, error) {
	m.mu.Lock()
	if m.sessions[id] == closed {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	closed.Close()
	return m.runtimeSession(ctx, id, turn, number)
}
