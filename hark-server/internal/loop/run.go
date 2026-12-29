package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/runs/end_run"
	"github.com/david/hark/hark-server/internal/runs/start_run"
)

const (
	defaultHoldLimit = 30 * time.Second
	runServerStopped = "the server stopped while the command ran"
)

// run is a command that was asked for with hark run and hasn't ended. asker is the session that asked, or none for the
// user.
type run struct {
	id      events.RunID
	asker   events.Spawner
	command events.RunCommand
	cwd     events.Dir
	hold    bool
	started bool
}

func newRun(e events.RunRequested, by core.Actor) (*run, error) {
	asker := events.NoSpawner()
	if id, ok := strings.CutPrefix(by.String(), "session:"); ok {
		session, err := events.ParseSessionID(id)
		if err != nil {
			return nil, err
		}
		asker = events.SpawnedBy(session)
	}
	return &run{id: e.RunID, asker: asker, command: e.Command, cwd: e.Cwd, hold: e.HoldNextTurn.Bool()}, nil
}

func (p *projection) run(id events.RunID) *run {
	i := slices.IndexFunc(p.runs, func(r *run) bool { return r.id == id })
	if i < 0 {
		return nil
	}
	return p.runs[i]
}

// held says whether the next turn waits for a command: for its end if that was asked for, and always for its start. The
// last turn's worker may leave just after reconcileRuns saw it, and the next turn would then start before the command.
// One that was asked for during a turn holds only the turn after it, as it starts once that turn has ended.
func (p *projection) held() bool {
	return slices.ContainsFunc(p.runs, func(r *run) bool { return r.hold || !r.started })
}

// gone says why the session that asked for the run can't act any more, if so.
func (r *run) gone(sessions map[events.SessionID]*projection) error {
	id, ok := r.asker.Session()
	if !ok || sessions[id] == nil {
		return nil
	}
	switch p := sessions[id]; {
	case p.killedBy != nil:
		return fmt.Errorf("the command was stopped: session %s, which asked for it, was killed", id)
	case p.archived:
		return fmt.Errorf("the command was stopped: session %s, which asked for it, was archived", id)
	}
	return nil
}

// reconcileRuns starts the runs that are due and stops those whose asker is gone. A run is due while the session has no
// worker, which also covers a turn that is about to start. Only this goroutine makes workers, so no turn starts
// meanwhile.
func (m *Manager) reconcileRuns(sessions map[events.SessionID]*projection) {
	for id, p := range sessions {
		for _, r := range p.runs {
			gone := r.gone(sessions)
			switch {
			case r.started:
				m.checkRun(id, r.id, gone)
			case gone != nil || p.openTurn == nil && m.worker(id) == nil:
				r.started = m.startRun(id, *r)
			}
		}
	}
}

// startRun records that the run started, then runs its command: in that order, so that no crash makes it run twice.
func (m *Manager) startRun(id events.SessionID, r run) bool {
	started, err := start_run.Handle(m.ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), start_run.Parse(id, r.id, r.asker))
	if err != nil && m.ctx.Err() == nil {
		m.cfg.Log.Error("starting a command failed", "session", id, "run", r.id, "err", err)
		time.AfterFunc(time.Second, m.wakeUp)
	}
	if !started {
		return false
	}
	var token string
	ctx, stop := m.trackRun(r.id)
	if asker, ok := r.asker.Session(); ok {
		m.mu.Lock()
		token = m.tokens.issue(asker)
		m.mu.Unlock()
	}
	m.wg.Go(func() {
		defer m.forgetRun(r.id)
		defer stop(nil)
		m.endRun(id, r.id, m.runCommand(ctx, id, r, token))
	})
	return true
}

// checkRun stops a running command whose asker is gone. A run that started and that this server doesn't run was cut
// off, as when the last server stopped: it ends as failed and is never run again, or it would hold the next turn forever.
func (m *Manager) checkRun(id events.SessionID, runID events.RunID, gone error) {
	m.mu.Lock()
	stop := m.runs[runID]
	m.mu.Unlock()
	if stop != nil {
		if gone != nil {
			stop(gone)
		}
		return
	}
	_, stop = m.trackRun(runID)
	m.wg.Go(func() {
		defer m.forgetRun(runID)
		defer stop(nil)
		m.endRun(id, runID, end_run.Outcome{Error: runServerStopped})
	})
}

func (m *Manager) trackRun(id events.RunID) (context.Context, context.CancelCauseFunc) {
	ctx, stop := context.WithCancelCause(m.ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[id] = stop
	return ctx, stop
}

func (m *Manager) forgetRun(id events.RunID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runs, id)
}

// runCommand runs the command as its asker's bash would: with a token of its own and through the middleware, which it
// would get around otherwise. The user's has neither. A long output is saved with the session the run waits for.
func (m *Manager) runCommand(ctx context.Context, id events.SessionID, r run, token string) end_run.Outcome {
	if r.hold {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeoutCause(ctx, m.cfg.HoldLimit, fmt.Errorf("the command held the next turn for over %s, so it was stopped", m.cfg.HoldLimit))
		defer stop()
	}
	stopped := func() end_run.Outcome {
		if m.ctx.Err() != nil {
			return end_run.Outcome{Error: runServerStopped}
		}
		return end_run.Outcome{Error: context.Cause(ctx).Error()}
	}
	env, middleware := m.env(), []protocol.Middleware(nil)
	asker, asked := r.asker.Session()
	if asked {
		spawner, err := m.spawnerOf(ctx, asker)
		if ctx.Err() != nil {
			return stopped()
		}
		if err != nil {
			return end_run.Outcome{Error: "the command could not be started: " + err.Error()}
		}
		env, middleware = bash.SessionEnv(env, asker.String(), token, parentOf(spawner)), m.cfg.Middleware
	}
	env = append(env, "HARK_RUN_ID="+r.id.String(), bash.MaxOutputVariable+"="+strconv.FormatInt(m.cfg.MaxOutput, 10))
	// Where the settings are, not what is in them: that may be secret, and a run's output is recorded.
	if m.cfg.ConfigFile != "" {
		env = append(env, bash.ConfigVariable+"="+m.cfg.ConfigFile)
	}
	if m.cfg.ConfigDir != "" {
		env = append(env, bash.ConfigDirVariable+"="+m.cfg.ConfigDir, bash.ConfigFilesVariable+"="+strings.Join(m.configFiles(), string(os.PathListSeparator)))
	}
	request := bash.Request{Command: shellCommand(r.command), Description: "Run a command asked for with hark run"}
	if asked {
		request.Session = asker.String()
	}
	// No turn waits for it, so it may take as long as it likes.
	unlimited := append(bash.ExecArgv(m.cfg.HarkPath, m.cfg.MaxOutput, m.spillDir(id)), "--timeout", "0s")
	response := bash.Chain{
		Argv:      bash.ChainArgv(middleware, unlimited),
		Dir:       r.cwd.String(),
		Env:       env,
		MaxOutput: m.cfg.MaxOutput,
		// The user's commands are kept under no session, so only the server's end stops what they leave running.
		Started: func(pgid int) {
			if group := m.openGroup(asker, pgid); group != nil {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.addGroup(asker, processGroup{group: group})
			}
		},
	}.Run(ctx, request)
	if ctx.Err() != nil && response == bash.Interrupted {
		return stopped()
	}
	return end_run.Outcome{ExitCode: response.ExitCode, Stdout: response.Stdout, Stderr: response.Stderr}
}

func (m *Manager) spawnerOf(ctx context.Context, id events.SessionID) (events.Spawner, error) {
	var spawner events.Spawner
	err := core.Load(ctx, m.cfg.Store, core.NewFact(&spawner, []core.Tag{id.Tag()},
		core.On(func(_ events.Spawner, e events.SessionCreated) events.Spawner { return e.SpawnedBy }),
	))
	return spawner, err
}

// endRun records the run's end, or a simple failure when it can't be recorded as it is.
func (m *Manager) endRun(id events.SessionID, runID events.RunID, outcome end_run.Outcome) {
	end := func(outcome end_run.Outcome) error {
		command, err := end_run.Parse(id, runID, outcome)
		if err != nil {
			return err
		}
		return m.record(m.ctx, func(ctx context.Context) error {
			return end_run.Handle(ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
		}, "recording", "run end", "session", id, "run", runID)
	}
	err := end(outcome)
	if err != nil && !errors.As(err, &core.StorageError{}) {
		m.cfg.Log.Error("a run's end can't be recorded as it is", "session", id, "run", runID, "err", err)
		err = end(end_run.Outcome{Error: unsaved("the command's end could not be recorded as it was", err)})
	}
	if err != nil {
		m.cfg.Log.Error("ending a run failed", "session", id, "run", runID, "err", err)
	}
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+:,./-][A-Za-z0-9_@%+=:,./-]*$`)

// shellCommand is the command for bash -c. Words that need no quotes get none, so that middleware can recognise the
// command as if the agent had typed it.
func shellCommand(command events.RunCommand) string {
	words := command.Words()
	for i, word := range words {
		if !plainWord.MatchString(word) || i == 0 && strings.Contains(word, "=") {
			words[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
	}
	return strings.Join(words, " ")
}
