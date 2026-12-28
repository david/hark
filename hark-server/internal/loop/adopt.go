package loop

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/processes"
)

// foundProcess is a runner's process that another server started, so this one can't wait for it as its parent.
type foundProcess struct{ processes.ProcessID }

func (p foundProcess) Wait() error {
	if !p.Alive() {
		return errGoneBefore
	}
	p.ProcessID.Wait()
	return nil
}

// openTurn is one that the last server left open: with a runner's ID, or "" if it was given to none.
type openTurn struct {
	runner    string
	stoppedBy *caller
}

var errGoneBefore = errors.New("it was gone when the server started")

// adopt takes over what the last server left running. The turns are up to recover, once the log is read.
func (m *Manager) adopt(ctx context.Context) error {
	if err := m.cfg.Store.Do(ctx, m.disown); err != nil {
		return err
	}
	q := m.cfg.Store.Queries()
	runners, err := q.ListRunners(ctx)
	if err != nil {
		return err
	}
	groups, err := q.ListProcessGroups(ctx)
	if err != nil {
		return err
	}
	tokens, err := q.ListSessionTokens(ctx)
	if err != nil {
		return err
	}
	open, err := q.ListOpenTurns(ctx)
	if err != nil {
		return err
	}
	for _, row := range open {
		turn := openTurn{runner: row.RunnerID}
		if row.StoppedBy != "" {
			actor, client, err := core.ParseMetadata([]byte(row.StoppedBy))
			if err != nil {
				return err
			}
			turn.stoppedBy = &caller{actor, client}
		}
		m.open[row.TurnID] = turn
	}
	// A session's tokens hold while anything of it may still use them.
	alive := map[events.SessionID]bool{}
	for _, row := range runners {
		session, err := events.ParseSessionID(row.SessionID)
		if err != nil {
			return err
		}
		r := newLiveRunner(row.ID, session)
		r.adopted = true
		copy(r.secret[:], row.SecretSum)
		process := processes.ProcessID{Boot: row.Boot, PID: int(row.Pid), Started: row.Started, Session: int(row.Leader)}
		r.process, r.on, r.seq = foundProcess{process}, row.RuntimeSession, row.LastSeq
		m.runners[r.id] = r
		alive[session] = alive[session] || process.Alive()
	}
	var ids []processes.ProcessID
	for _, row := range groups {
		ids = append(ids, processes.ProcessID{Boot: row.Boot, PID: int(row.Pid), Started: row.Started, Session: int(row.Leader)})
	}
	found := processes.FindGroups(ids)
	var gone []processGroup
	for i, row := range groups {
		session, err := events.ParseSessionID(row.SessionID)
		if err != nil {
			return err
		}
		group := found[i]
		if group == nil {
			gone = append(gone, processGroup{runner: row.RunnerID, call: row.ToolCallID})
			continue
		}
		if r := m.runners[row.RunnerID]; r != nil && row.Ended == 0 {
			r.groups[row.ToolCallID] = group
		}
		m.addGroup(session, processGroup{group, row.RunnerID, row.ToolCallID})
		alive[session] = true
	}
	var stale [][]byte
	for _, row := range tokens {
		session, err := events.ParseSessionID(row.SessionID)
		if err != nil {
			return err
		}
		if !alive[session] {
			stale = append(stale, row.Sum)
			continue
		}
		m.tokens.bySum[[sha256.Size]byte(row.Sum)] = session
	}
	return m.forget(ctx, gone, stale)
}

// disown forgets all processes in a copy of the database: they are those of the server that the original has.
func (m *Manager) disown(ctx context.Context, q *core.Queries) error {
	file, err := q.ServedFile(ctx)
	if err != nil {
		return err
	}
	if file == m.cfg.DBFile {
		return nil
	}
	if file != "" {
		m.cfg.Log.Info("the database is a copy, so the processes of the original's server are left alone")
		for _, forget := range []func(context.Context) error{q.DeleteRunners, q.DeleteProcessGroups, q.DeleteOpenTurns, q.DeleteSessionTokens} {
			if err := forget(ctx); err != nil {
				return err
			}
		}
	}
	return q.SetServedFile(ctx, m.cfg.DBFile)
}

// forget is for groups that are gone and for tokens that hold no more.
func (m *Manager) forget(ctx context.Context, groups []processGroup, sums [][]byte) error {
	if len(groups) == 0 && len(sums) == 0 {
		return nil
	}
	return m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error {
		for _, g := range groups {
			if err := q.DeleteProcessGroup(ctx, core.DeleteProcessGroupParams{RunnerID: g.runner, ToolCallID: g.call}); err != nil {
				return err
			}
		}
		for _, sum := range sums {
			if err := q.DeleteSessionToken(ctx, sum); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *Manager) saveRunner(ctx context.Context, r *liveRunner, process processes.ProcessID, token string) error {
	return m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error {
		if err := q.InsertRunner(ctx, core.InsertRunnerParams{
			ID:             r.id,
			SessionID:      r.session.String(),
			SecretSum:      r.secret[:],
			Boot:           process.Boot,
			Pid:            int64(process.PID),
			Started:        process.Started,
			Leader:         int64(process.Session),
			RuntimeSession: r.on,
		}); err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(token))
		return q.InsertSessionToken(ctx, core.InsertSessionTokenParams{Sum: sum[:], SessionID: r.session.String()})
	})
}

func (m *Manager) saveGroup(ctx context.Context, r *liveRunner, call string, id processes.ProcessID) error {
	return m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error {
		return q.InsertProcessGroup(ctx, core.InsertProcessGroupParams{
			RunnerID:   r.id,
			ToolCallID: call,
			SessionID:  r.session.String(),
			Boot:       id.Boot,
			Pid:        int64(id.PID),
			Started:    id.Started,
			Leader:     int64(id.Session),
		})
	})
}

// forgetRunner is for one whose process is gone, with the groups that ended with it and the token, if not empty. If it
// fails, the next server finds the same.
func (m *Manager) forgetRunner(r *liveRunner, token string) {
	var gone []processGroup
	m.mu.Lock()
	for call := range r.groups {
		gone = append(gone, processGroup{runner: r.id, call: call})
	}
	m.mu.Unlock()
	var sums [][]byte
	if token != "" {
		sum := sha256.Sum256([]byte(token))
		sums = append(sums, sum[:])
	}
	err := attempt(context.Background(), func(ctx context.Context) error {
		if err := m.forget(ctx, gone, sums); err != nil {
			return err
		}
		return m.cfg.Store.Do(ctx, func(ctx context.Context, q *core.Queries) error { return q.DeleteRunner(ctx, r.id) })
	})
	if err != nil {
		m.cfg.Log.Warn("forgetting a session's runner failed", "session", r.session, "err", err)
	}
}
