package loop

import (
	"context"
	"errors"

	"hark/core"
	"hark/events"
	"hark/runtimes"
	"hark/sessions/end_compaction"
	"hark/sessions/start_compaction"
)

const (
	compactionServerStopped = "the server stopped during the compaction"
	compactionKilled        = "the session was killed during the compaction"
)

// compaction is one that was requested and hasn't ended.
type compaction struct {
	started bool
}

func (c *compaction) waits() bool {
	return c != nil && !c.started
}

// CanCompact says whether a runtime can compact a session; one this server doesn't have can't.
func (m *Manager) CanCompact(name events.RuntimeName) bool {
	_, ok := m.cfg.Runtimes[name].(runtimes.Compactor)
	return ok
}

// startCompaction starts the session's waiting compaction, unless a turn runs or it can't be compacted any more, and
// says whether it did. A request outlives a restart: nothing has been forked yet, so nothing is lost.
func (m *Manager) startCompaction(id events.SessionID) bool {
	started, err := start_compaction.Handle(m.ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), start_compaction.Parse(id))
	if err != nil && m.ctx.Err() == nil {
		m.cfg.Log.Error("starting a compaction failed", "session", id, "err", err)
	}
	if started {
		m.launchCompaction(id)
	}
	return started
}

func (m *Manager) launchCompaction(id events.SessionID) {
	ctx, cancel := context.WithCancel(m.ctx)
	m.mu.Lock()
	m.compactions[id] = cancel
	m.mu.Unlock()
	m.wg.Go(func() {
		defer func() {
			cancel()
			m.mu.Lock()
			delete(m.compactions, id)
			m.mu.Unlock()
		}()
		outcome := m.compact(ctx, id)
		if outcome.Error != "" {
			switch {
			case m.ctx.Err() != nil:
				outcome.Error = compactionServerStopped
			case ctx.Err() != nil:
				outcome.Error = compactionKilled
			}
		}
		m.endCompaction(id, outcome)
	})
}

// compact has a fork of the session's runtime session compacted, beside its turns, which carry on in the original.
func (m *Manager) compact(ctx context.Context, id events.SessionID) end_compaction.Outcome {
	spec, _, err := m.sessionSpec(ctx, id)
	if err != nil {
		return end_compaction.Outcome{Error: err.Error()}
	}
	compactor, ok := spec.runtime.(runtimes.Compactor)
	if !ok {
		return end_compaction.Outcome{Error: "the session's runtime can't compact it"}
	}
	done, err := compactor.Compact(ctx, spec.SessionSpec)
	if err != nil {
		return end_compaction.Outcome{Error: err.Error()}
	}
	used, err := usage(done.Usage)
	if err != nil {
		return end_compaction.Outcome{Error: err.Error()}
	}
	return end_compaction.Outcome{
		RuntimeSessionID: done.RuntimeSessionID,
		Trigger:          done.Trigger,
		PreTokens:        done.PreTokens,
		Usage:            used,
		CostUSD:          done.CostUSD,
		RuntimeCostUSD:   done.RuntimeCostUSD,
	}
}

// endCompaction records the compaction's end, or a simple failure when it can't be recorded as it is.
func (m *Manager) endCompaction(id events.SessionID, outcome end_compaction.Outcome) {
	end := func(outcome end_compaction.Outcome) error {
		command, err := end_compaction.Parse(id, outcome)
		if err != nil {
			return err
		}
		return m.record(m.ctx, func(ctx context.Context) error {
			return end_compaction.Handle(ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
		}, "recording", "compaction end", "session", id)
	}
	err := end(outcome)
	if err != nil && !errors.As(err, &core.StorageError{}) {
		m.cfg.Log.Error("a compaction's end can't be recorded as it is", "session", id, "err", err)
		var earlier []string
		if outcome.Error != "" {
			earlier = []string{outcome.Error}
		}
		err = end(end_compaction.Outcome{Error: unsaved("the compaction's end could not be recorded as it was", err, earlier...)})
	}
	if err != nil {
		m.cfg.Log.Error("ending a compaction failed", "session", id, "err", err)
	}
}

// binding is the runtime session a session is bound to, or "none", and the compacted fork that takes its place at the
// next turn: the latest one no turn has run on yet.
type binding struct {
	bound    string
	fork     *pendingFork
	covering events.LogPosition
}

type pendingFork struct {
	id       events.RuntimeSessionID
	coversTo events.LogPosition
}

func bindingFact(id events.SessionID, value *binding) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.On(func(b binding, e events.RuntimeSessionBound) binding {
			// A turn may still bind an older fork after a newer one is done. Any other start means the fork was lost.
			if e.Start != events.StartedCompaction || b.fork != nil && b.fork.id == e.RuntimeSessionID {
				b.fork = nil
			}
			b.bound = e.RuntimeSessionID.String()
			return b
		}),
		core.On(func(b binding, e events.CompactionStarted) binding { b.covering = e.CoversTo; return b }),
		core.On(func(b binding, e events.SessionCompacted) binding {
			if fork, ok := e.Fork.Fork(); ok {
				b.fork = &pendingFork{id: fork.RuntimeSessionID, coversTo: b.covering}
			}
			return b
		}),
	)
}
