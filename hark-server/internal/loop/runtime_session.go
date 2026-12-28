package loop

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

const noRuntimeSession = "none"

// sessionRunner returns the session's runner, or launches one on the runtime session that the turn starts from. A runtime
// session that waits to take over takes the open one's place here, before the turn reaches the runtime, so a turn never changes context midway.
//
// A runtime session that a fork's history has too is never written to again: the original's next turn and the fork's
// first each start on a copy of it, so each has exactly the conversation up to the fork. This reads the forks after the
// turn's start was recorded, and none can be made while the turn runs, so it can't miss one.
//
// A turn that goes back to the current one, as no turn on a later one was surely received, starts on a copy too: that
// records a binding, without which the later one would be taken for the one the turn ran on.
func (m *Manager) sessionRunner(ctx context.Context, id events.SessionID, turn events.TurnID, number int) (*liveRunner, error) {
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
		if resume.Briefing, err = replacedBriefing(ctx, m.cfg.Store, id, turn, waiting.CoversTo.Int()); err != nil {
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
	current, err := m.takeCurrent(ctx, id, *resume)
	if current != nil || err != nil {
		return current, err
	}
	resume.Before = number
	if resume.Checkpoint, err = Checkpoint(ctx, m.cfg.Store, id, turn); err != nil {
		return nil, err
	}
	return m.launch(ctx, id, spec)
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

// takeCurrent returns the session's runner if the turn can go on in it. Otherwise it stops it, and waits until no runner
// is on the runtime session that the turn starts from. For a copy that includes the original's, idle since the fork and
// of no more use to it: a runtime may save the last reply only as it exits.
func (m *Manager) takeCurrent(ctx context.Context, id events.SessionID, resume protocol.Resume) (*liveRunner, error) {
	m.mu.Lock()
	if r := m.current[id]; r != nil && resume.Start == "" {
		if r.idle != nil {
			r.idle.Stop()
		}
		m.mu.Unlock()
		return r, nil
	}
	for other, r := range m.current {
		if other == id || resume.Copy && r.on == resume.RuntimeSessionID {
			m.stopRunner(other)
		}
	}
	var leaving []*liveRunner
	for _, r := range m.runners {
		if r.on == resume.RuntimeSessionID && m.current[r.session] != r {
			leaving = append(leaving, r)
		}
	}
	m.mu.Unlock()
	timeout := time.After(m.cfg.ExitTimeout)
	for _, r := range leaving {
		select {
		case <-r.exited:
			continue
		case <-timeout:
			m.cfg.Log.Warn("the process before a turn is still on its runtime session, so it is killed", "session", id, "runtimeSession", resume.RuntimeSessionID)
			for _, r := range leaving {
				r.process.Kill()
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-r.exited:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, nil
}

// replace makes way for another runner after one that takes no more turns and leaves by itself.
func (m *Manager) replace(r *liveRunner) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current[r.session] == r {
		delete(m.current, r.session)
	}
}

type sessionSpec struct {
	protocol.Session
	runtime events.RuntimeName
	spawner events.Spawner
	bound   sessions.Binding
	// sharedTo is the last position that another session's history has too: the fork point of a fork, or of the latest
	// session forked from this one.
	sharedTo int64
}

// sessionSpec is what a runtime needs to launch the session on the runtime session it is bound to.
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
	spec.runtime = created.Runtime
	if !slices.Contains(m.cfg.Runtimes, spec.runtime) {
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
	spec.Session = protocol.Session{
		SessionID:    id.String(),
		Model:        created.Model.String(),
		Effort:       created.Effort.String(),
		Cwd:          created.Cwd.String(),
		SystemPrompt: created.SystemPrompt.String(),
		Options:      optionsJSON,
		Resume:       protocol.Resume{RuntimeSessionID: current, Note: forkNote(*created, turns.inherited)},
	}
	return spec, nil
}
