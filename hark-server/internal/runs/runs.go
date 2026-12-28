// Package runs has what the slices about runs share: commands that hark runs for a session or the user once a
// session's turn has ended.
package runs

import (
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

// Asker is whether the session that asked for a run can still act.
type Asker struct {
	killed, archived bool
}

func AskerOf(id events.SessionID, value *Asker) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.On(func(a Asker, _ events.SessionKilled) Asker { a.killed = true; return a }),
		core.On(func(a Asker, _ events.SessionArchived) Asker { a.archived = true; return a }),
		core.On(func(a Asker, _ events.SessionUnarchived) Asker { a.archived = false; return a }),
	)
}

// Refuse says why the session can't have a command run, if it can't.
func (a Asker) Refuse(id events.SessionID) error {
	switch {
	case a.killed:
		return sessions.ErrKilled{SessionID: id}
	case a.archived:
		return sessions.ErrArchived{SessionID: id}
	}
	return nil
}
