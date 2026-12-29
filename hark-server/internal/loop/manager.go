package loop

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/messages/send_context_changes"
	"github.com/david/hark/hark-server/internal/processes"
	"github.com/david/hark/hark-server/internal/turns/end_turn"
	"github.com/david/hark/hark-server/internal/turns/start_turn"
)

const (
	endTimeout    = 5 * time.Second
	serverStopped = "the server stopped during the turn"
)

type Config struct {
	Store *core.EventStore
	// Transients gets the events that are never stored.
	Transients *core.Transients
	// Runtimes are those that sessions can run on.
	Runtimes []events.RuntimeName
	// StopTimeout is how long a runner that was told to stop may take before it is killed: longer than it needs to kill
	// a runtime and a command that don't end by themselves.
	StopTimeout time.Duration
	// Launch starts a runner, which then calls Orders and Record. It calls started before the runner does anything, and
	// fails if that does.
	Launch func(start protocol.Start, started func(processes.ProcessID) error) (Process, error)
	// Patience is how long a runner goes on without a server.
	Patience time.Duration
	// ConnectTimeout is how long a runner that the last server started may take to connect before it is killed.
	ConnectTimeout time.Duration
	// IdleTimeout is how long a runner waits for its session's next turn.
	IdleTimeout time.Duration
	NewID       func() uuid.UUID
	Now         func() time.Time
	Log         *slog.Logger

	// HarkPath is the program hark-server.
	HarkPath string
	Socket   string
	DataDir  string
	// DBFile tells the database's file from a copy of it.
	DBFile string
	// ConfigFile is the server's hark.toml, whose path runners and runs get, empty when it had none.
	ConfigFile string
	// ConfigDir is the directory of hark.toml, also when there is none, where the programs that the server starts have
	// settings files of their own.
	ConfigDir   string
	MaxOutput   int64
	BashTimeout time.Duration
	Middleware  []protocol.Middleware
	Env         []string
	TextFlush   time.Duration
	Context     send_context_changes.Observer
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
	// processes counts the runners, which outlive the work that wg counts.
	processes sync.WaitGroup
	wake      chan struct{}
	// leaving is closed when the server leaves its runners to the next one, and recovered once it is known what the last
	// one's are to do.
	leaving   chan struct{}
	recovered chan struct{}

	mu      sync.Mutex
	workers map[events.SessionID]*worker
	// runners holds every runner until its process is gone, by its ID, and current the one that a session's next turn
	// is given to.
	runners map[string]*liveRunner
	current map[events.SessionID]*liveRunner
	tokens  tokens
	// open has the turns that the last server left open, until recover takes them up.
	open    map[string]openTurn
	groups  map[events.SessionID][]processGroup
	windows map[events.MessageID]sentFrom
	// runs holds what stops each run that this server started or is ending.
	runs map[events.RunID]context.CancelCauseFunc
	// seenConfig has the names of all settings files that were ever seen in ConfigDir.
	seenConfig []string
}

type worker struct {
	sessionID events.SessionID
	ctx       context.Context
	cancel    context.CancelFunc
	turn      events.TurnID
	stoppedBy *caller
	// turnStarted and turnEnding bound the time in which an interrupt is the turn's.
	turnStarted bool
	turnEnding  bool
	runner      *liveRunner
	said        chan said
	// started is nil for a turn of the last server until something needs it.
	started *start_turn.Started
	// unsaved is why the turn's end isn't recorded, if so, once done is closed.
	unsaved error
	done    chan struct{}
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

func (m *Manager) Interrupt(ctx context.Context, id events.SessionID, actor core.Actor, client core.ClientLabel) bool {
	m.mu.Lock()
	w := m.workers[id]
	if w == nil || !w.turnStarted || w.turnEnding {
		m.mu.Unlock()
		return false
	}
	if w.stoppedBy != nil {
		m.mu.Unlock()
		return true
	}
	w.stoppedBy = &caller{actor, client}
	m.mu.Unlock()
	// First, so that also the next server knows who it was.
	by, err := core.Metadata(actor, client)
	if err == nil {
		err = m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error {
			return q.SetOpenTurnStopped(ctx, core.SetOpenTurnStoppedParams{StoppedBy: by, TurnID: w.turn.String()})
		})
	}
	if err != nil {
		m.cfg.Log.Warn("saving who interrupted a turn failed", "session", id, "turn", w.turn, "err", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := w.runner; r != nil && r.turn == w.turn.String() {
		r.stoppedBy = w.stoppedBy
		r.tell()
	}
	return true
}

// give orders the runner to run the worker's turn, and to stop it if it was already interrupted.
func (m *Manager) give(w *worker, r *liveRunner, order *protocol.Turn) error {
	turn := w.turn.String()
	// First, so that it is never given to a second runner.
	if err := m.record(w.ctx, func(ctx context.Context) error {
		return m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error {
			return q.SetOpenTurnRunner(ctx, core.SetOpenTurnRunnerParams{RunnerID: r.id, TurnID: turn})
		})
	}, "recording", "a turn's runner", "session", w.sessionID, "turn", turn); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w.runner = r
	r.turn, r.order, r.stoppedBy = turn, order, w.stoppedBy
	r.tell()
	return nil
}

func (m *Manager) stoppedBy(w *worker) *caller {
	m.mu.Lock()
	defer m.mu.Unlock()
	return w.stoppedBy
}

// ending returns who stopped the turn, if anyone. An interrupt that comes later finds no turn, rather than be told that
// it stopped one that the log has as completed.
func (m *Manager) ending(w *worker) *caller {
	m.mu.Lock()
	defer m.mu.Unlock()
	w.turnEnding = true
	return w.stoppedBy
}

func (m *Manager) worker(id events.SessionID) *worker {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workers[id]
}

// Start fails only when it can't read what the last server left running.
func Start(ctx context.Context, cfg Config) (*Manager, error) {
	ctx, cancel := context.WithCancel(ctx)
	if cfg.ExitTimeout == 0 {
		cfg.ExitTimeout = 10 * time.Second
	}
	if cfg.StopTimeout == 0 {
		cfg.StopTimeout = 15 * time.Second
	}
	if cfg.Patience == 0 {
		cfg.Patience = time.Hour
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 30 * time.Second
	}
	if cfg.HoldLimit == 0 {
		cfg.HoldLimit = defaultHoldLimit
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 5 * time.Minute
	}
	m := &Manager{
		cfg:       cfg,
		ctx:       ctx,
		cancel:    cancel,
		wake:      make(chan struct{}, 1),
		leaving:   make(chan struct{}),
		recovered: make(chan struct{}),
		open:      map[string]openTurn{},
		workers:   map[events.SessionID]*worker{},
		runners:   map[string]*liveRunner{},
		current:   map[events.SessionID]*liveRunner{},
		tokens:    tokens{bySum: map[[32]byte]events.SessionID{}},
		groups:    map[events.SessionID][]processGroup{},
		windows:   map[events.MessageID]sentFrom{},
		runs:      map[events.RunID]context.CancelCauseFunc{},
	}
	m.configFiles()
	if err := m.adopt(ctx); err != nil {
		cancel()
		return nil, err
	}
	m.wg.Go(m.supervise)
	return m, nil
}

// Detach ends every run, and leaves the turns and their runners to the next server.
func (m *Manager) Detach() {
	close(m.leaving)
	m.cancel()
	m.wg.Wait()
	m.mu.Lock()
	var runs []processGroup
	for _, groups := range m.groups {
		for _, g := range groups {
			if g.runner == "" {
				runs = append(runs, g)
			}
		}
	}
	m.mu.Unlock()
	killGroups(runs)
}

func (m *Manager) isLeaving() bool {
	select {
	case <-m.leaving:
		return true
	default:
		return false
	}
}

// Stop ends every turn and run, and returns once their ends are recorded and no runner is left. The runners need the
// server to go on serving Orders and Record meanwhile.
func (m *Manager) Stop() {
	m.cancel()
	m.wg.Wait()
	m.mu.Lock()
	var groups []processGroup
	for id, left := range m.groups {
		groups = append(groups, left...)
		delete(m.groups, id)
	}
	for _, r := range m.runners {
		m.stopRunner(r.session)
	}
	m.mu.Unlock()
	killGroups(groups)
	m.processes.Wait()
}

type projection struct {
	pending     int
	openTurn    *events.TurnID
	killedBy    *caller
	archived    bool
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
	events.RunRequested{}.Type(),
	events.RunStarted{}.Type(),
	events.RunEnded{}.Type(),
}}}

func (m *Manager) supervise() {
	s := &state{sessions: map[events.SessionID]*projection{}, notices: map[events.MessageID]notice{}}
	var position int64
	recovered := false
	defer func() {
		if !recovered {
			m.watchAdopted()
			close(m.recovered)
		}
	}()
	for {
		changed := m.cfg.Store.Changed()
		// A stop has to know what the last server left running, so it doesn't cut the read off.
		batch, last, err := m.cfg.Store.Read(context.WithoutCancel(m.ctx), watched, position, 0)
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
			m.watchAdopted()
			close(m.recovered)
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

// recover goes on with the turns that the last server left open: with one that a runner has, once that connects, and with
// one that was given to none, as if it had just started. The others end. Each is recorded on its own, so a failing
// database holds up only its session: no turn starts in it until the projection has read the end.
func (m *Manager) recover(sessions map[events.SessionID]*projection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, p := range sessions {
		if p.openTurn == nil {
			continue
		}
		turn := *p.openTurn
		left, known := m.open[turn.String()]
		holder := m.runners[left.runner]
		if !known || holder == nil && left.runner != "" {
			m.wg.Go(func() {
				m.endTurn(id, turn, end_turn.Outcome{
					Reason:     events.TurnFailed,
					Errors:     []string{serverStopped},
					StopReason: events.NoStopReason().String(),
					Usage:      events.NoUsage(),
					Received:   m.answered(id, turn),
				}, caller{core.SystemActor(), core.NoClient()}, func(context.Context, *core.Queries) error { return nil })
			})
			continue
		}
		w := m.newWorker(id, turn)
		w.turnStarted, w.stoppedBy = true, left.stoppedBy
		if holder != nil {
			w.runner, holder.turn, holder.stoppedBy = holder, turn.String(), left.stoppedBy
		}
		m.workers[id] = w
		m.wg.Go(func() {
			defer m.finished(w)
			m.finishTurn(w, core.WindowID{})
		})
	}
	for _, r := range m.runners {
		if w := m.workers[r.session]; w == nil || w.runner != r {
			m.end(r)
		}
	}
	clear(m.open)
}

// watchAdopted starts to wait for the last server's runners. Until then none counts as gone.
func (m *Manager) watchAdopted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runners {
		m.processes.Go(func() { m.watch(r) })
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
		turn, err := events.NewTurnID(m.cfg.NewID())
		if err != nil {
			m.cfg.Log.Error("starting a turn failed", "session", id, "err", err)
			continue
		}
		w := m.newWorker(id, turn)
		m.workers[id] = w
		m.wg.Go(func() {
			defer m.finished(w)
			m.runTurn(w)
		})
	}
}

func (m *Manager) newWorker(id events.SessionID, turn events.TurnID) *worker {
	ctx, cancel := context.WithCancel(m.ctx)
	return &worker{sessionID: id, ctx: ctx, cancel: cancel, turn: turn, said: make(chan said, 1), done: make(chan struct{})}
}

// killed stops the session's turn, and then ends the processes its turns left running. A running command is the runner's
// to stop, so that it is recorded as interrupted: the worker wakes the next pass once it's gone.
func (m *Manager) killed(id events.SessionID, by caller) {
	m.mu.Lock()
	m.forgetWindows(id)
	if w := m.workers[id]; w != nil {
		m.drop(id, nil)
		m.mu.Unlock()
		m.stop(w, by)
		return
	}
	m.drop(id, m.takeGroups(id))
	m.stopRunner(id)
	m.mu.Unlock()
}

// archived revokes the session's token, kills the processes its turns left running and stops its runner; the next turn
// after unarchiving starts a new one, with a new token. A worker still finishing its last turn keeps them until it's gone and wakes the next pass.
func (m *Manager) archived(id events.SessionID) {
	m.mu.Lock()
	if m.workers[id] != nil {
		m.mu.Unlock()
		return
	}
	m.drop(id, m.takeGroups(id))
	m.stopRunner(id)
	m.mu.Unlock()
}

// takeGroups needs mu held.
func (m *Manager) takeGroups(id events.SessionID) []processGroup {
	groups := m.groups[id]
	delete(m.groups, id)
	return groups
}

// drop revokes the session's tokens and ends the groups, in the background. It needs mu held.
func (m *Manager) drop(id events.SessionID, groups []processGroup) {
	sums := m.tokens.revoke(id)
	if len(sums) == 0 && len(groups) == 0 {
		return
	}
	m.wg.Go(func() {
		killGroups(groups)
		// The next server ends what this one didn't, as the session is still killed or archived then.
		if err := attempt(m.ctx, func(ctx context.Context) error { return m.forget(ctx, groups, sums) }); err != nil {
			m.cfg.Log.Warn("forgetting a session's processes failed", "session", id, "err", err)
		}
	})
}

func (m *Manager) finished(w *worker) {
	w.cancel()
	m.mu.Lock()
	delete(m.workers, w.sessionID)
	if r := w.runner; r != nil {
		r.order = nil
		if r.adopted && !m.isLeaving() {
			m.end(r)
		}
	}
	m.startIdle(w.sessionID)
	m.mu.Unlock()
	close(w.done)
	m.wakeUp()
}

func (m *Manager) wakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
