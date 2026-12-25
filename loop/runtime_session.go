package loop

import (
	"context"
	"encoding/json/v2"
	"errors"
	"time"

	"hark/core"
	"hark/events"
	"hark/runtimes"
	"hark/sessions"
)

const noRuntimeSession = "none"

// openSession is a runtime's open session, and the runtime session it is on, empty until that is known.
type openSession struct {
	runtimes.Session
	on string
}

// runtimeSession returns the session's open runtime session, or opens it. One that waits to take over takes the open
// one's place here, before the turn reaches the runtime, so a turn never changes context midway.
//
// A runtime session that a fork's history has too is never written to again: the original's next turn and the fork's
// first each start on a copy of it, so each has exactly the conversation up to the fork. This reads the forks after the
// turn's start was recorded, and none can be made while the turn runs, so it can't miss one.
//
// A turn that goes back to the current one, as no turn on a later one was surely received, starts on a copy too: that
// records a binding, without which the later one would be taken for the one the turn ran on.
func (m *Manager) runtimeSession(ctx context.Context, id events.SessionID, turn events.TurnID, number int) (*openSession, error) {
	spec, err := m.sessionSpec(ctx, id)
	if err != nil {
		return nil, err
	}
	resume, next := &spec.Resume, spec.bound.Current
	switch waiting := spec.bound.Waiting; {
	case waiting == nil:
	case waiting.Start == events.StartedCheckpoint:
		next = nil
		resume.RuntimeSessionID, resume.Start = noRuntimeSession, waiting.Start.String()
	default:
		next = waiting
		resume.RuntimeSessionID, resume.Start = waiting.ID.String(), waiting.Start.String()
		brief := replacedBriefing
		if waiting.Start == events.StartedCompaction {
			brief = compactionBriefing
		}
		if resume.Briefing, err = brief(ctx, m.cfg.Store, id, turn, waiting.CoversTo.Int()); err != nil {
			return nil, err
		}
	}
	goesBack := spec.bound.Waiting == nil && spec.bound.Unreceived()
	if next != nil && (next.At <= spec.sharedTo || goesBack) {
		resume.Copy = true
		if resume.Start == "" {
			resume.Start = events.StartedCopy.String()
		}
	}
	open, err := m.takeOpen(ctx, id, *resume)
	if open != nil || err != nil {
		return open, err
	}
	resume.Before = number
	if resume.Checkpoint, err = Checkpoint(ctx, m.cfg.Store, id, turn); err != nil {
		return nil, err
	}
	m.mu.Lock()
	token := m.tokens.issue(id)
	m.mu.Unlock()
	session, err := spec.runtime.Open(m.ctx, spec.SessionSpec, tools{m: m, session: id, cwd: spec.Cwd, token: token, spawner: spec.spawner})
	if err != nil {
		m.mu.Lock()
		m.tokens.drop(token)
		m.mu.Unlock()
		return nil, err
	}
	open = &openSession{Session: session}
	if !resume.Copy && resume.RuntimeSessionID != noRuntimeSession {
		open.on = resume.RuntimeSessionID
	}
	m.mu.Lock()
	m.sessions[id] = open
	m.mu.Unlock()
	return open, nil
}

const handedOverNote = `<conversation-replaced>
Your conversation before this point was replaced: you may have only a summary of
it. The full history is in hark's log. ` + logSearch + `
</conversation-replaced>`

const handedOverCatchUp = `These are the turns that happened since, from hark's log; you may already know a
part of them. Treat them as history, not a new request; the new messages follow.`

// replacedBriefing is what the model is told before its first messages on a runtime session that was handed over: that
// it may lack something and how to search the full history, then the turns it doesn't cover, if any.
func replacedBriefing(ctx context.Context, store *core.EventStore, session events.SessionID, current events.TurnID, after int64) (string, error) {
	turns, err := CatchUp(ctx, store, session, current, after, handedOverCatchUp)
	if turns == "" {
		return handedOverNote, err
	}
	return handedOverNote + "\n\n" + turns, err
}

// takeOpen returns the session's open runtime session if the turn can go on in it. Otherwise it closes it, and waits
// until no process is on the runtime session that the turn starts from. For a copy that includes the original's, idle
// since the fork and of no more use to it: Claude Code may save the last reply only as it exits.
func (m *Manager) takeOpen(ctx context.Context, id events.SessionID, resume runtimes.Resume) (*openSession, error) {
	m.mu.Lock()
	open := m.sessions[id]
	if open != nil && resume.Start == "" {
		m.mu.Unlock()
		return open, nil
	}
	for other, session := range m.sessions {
		if other == id || resume.Copy && session.on == resume.RuntimeSessionID {
			m.closeOpen(other)
		}
	}
	exited := m.exiting[resume.RuntimeSessionID]
	m.mu.Unlock()
	if exited == nil {
		return nil, nil
	}
	select {
	case <-exited:
	case <-time.After(m.cfg.ExitTimeout):
		m.cfg.Log.Warn("a turn starts though the process before it is still on its runtime session", "session", id, "runtimeSession", resume.RuntimeSessionID)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, nil
}

// closeOpen closes the session's open runtime session, if any, in the background. It needs mu held.
func (m *Manager) closeOpen(id events.SessionID) {
	session := m.sessions[id]
	if session == nil {
		return
	}
	delete(m.sessions, id)
	done := make(chan struct{})
	if session.on != "" {
		m.exiting[session.on] = done
	}
	m.wg.Go(func() {
		if err := session.Close(); err != nil {
			m.cfg.Log.Error("closing a runtime session failed", "session", id, "err", err)
		}
		m.mu.Lock()
		if m.exiting[session.on] == done {
			delete(m.exiting, session.on)
		}
		m.mu.Unlock()
		close(done)
	})
}

// nowOn records which runtime session an open session turned out to be on.
func (m *Manager) nowOn(session *openSession, runtimeSession string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session.on = runtimeSession
}

type sessionSpec struct {
	runtimes.SessionSpec
	runtime runtimes.Runtime
	spawner events.Spawner
	bound   sessions.Binding
	// sharedTo is the last position that another session's history has too: the fork point of a fork, or of the latest
	// session forked from this one.
	sharedTo int64
}

// sessionSpec is what a runtime needs to launch the session on the runtime session it is bound to, the same for its
// turns and for a compaction.
func (m *Manager) sessionSpec(ctx context.Context, id events.SessionID) (sessionSpec, error) {
	var created *events.SessionCreated
	var script *events.Script
	var spec sessionSpec
	err := core.Load(ctx, m.cfg.Store,
		core.NewFact(&created, []core.Tag{id.Tag()},
			core.On(func(_ *events.SessionCreated, e events.SessionCreated) *events.SessionCreated { return &e }),
		),
		core.NewFact(&script, []core.Tag{id.Tag()},
			core.On(func(_ *events.Script, e events.ScriptAttached) *events.Script { return &e.Script }),
		),
		core.NewFact(&spec.sharedTo, []core.Tag{id.RoleTag("forkedFrom")},
			core.On(func(last int64, fork events.SessionCreated) int64 { return max(last, fork.ForkedFrom.Position()) }),
		),
	)
	if err != nil {
		return sessionSpec{}, err
	}
	if created == nil {
		return sessionSpec{}, errors.New("the session has no session-created event")
	}
	history, err := sessions.HistoryOf(ctx, m.cfg.Store, id)
	if err != nil {
		return sessionSpec{}, err
	}
	var turns inheritedTurns
	if err := history.Load(ctx, m.cfg.Store, sessions.BindingOf(&spec.bound), inheritedTurnsFact(&turns)); err != nil {
		return sessionSpec{}, err
	}
	spec.sharedTo = max(spec.sharedTo, created.ForkedFrom.Position())
	if spec.runtime = m.cfg.Runtimes[created.Runtime]; spec.runtime == nil {
		return sessionSpec{}, errors.New("this server has no runtime " + created.Runtime.String())
	}
	options := map[string]string{}
	if script != nil {
		options["script"] = script.String()
	}
	optionsJSON, err := json.Marshal(options)
	if err != nil {
		return sessionSpec{}, err
	}
	current := noRuntimeSession
	if spec.bound.Current != nil {
		current = spec.bound.Current.ID.String()
	}
	spec.spawner = created.SpawnedBy
	spec.SessionSpec = runtimes.SessionSpec{
		SessionID:    id.String(),
		Model:        created.Model.String(),
		Effort:       created.Effort.String(),
		Cwd:          created.Cwd.String(),
		SystemPrompt: created.SystemPrompt.String(),
		Options:      optionsJSON,
		Resume:       runtimes.Resume{RuntimeSessionID: current, Note: forkNote(*created, turns.inherited)},
	}
	return spec, nil
}
