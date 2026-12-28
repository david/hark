package unarchive_session

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	sessionID events.SessionID
}

func Parse(sessionID events.SessionID) Command {
	return Command{sessionID}
}

type state struct {
	exists, archived bool
}

func sessionState(id events.SessionID, s *state) core.Fact {
	return core.NewFact(s, []core.Tag{id.Tag()},
		core.On(func(s state, _ events.SessionCreated) state { s.exists = true; return s }),
		core.On(func(s state, _ events.SessionArchived) state { s.archived = true; return s }),
		core.On(func(s state, _ events.SessionUnarchived) state { s.archived = false; return s }),
	)
}

// Decide brings back only the named session; its children stay archived.
func Decide(_ core.Actor, command Command, s state) ([]core.Event, error) {
	if !s.exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	if !s.archived {
		return nil, nil
	}
	return []core.Event{events.SessionUnarchived{SessionID: command.sessionID}}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	for {
		var s state
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, s) },
			sessionState(command.sessionID, &s),
		)
		if !errors.Is(err, core.ErrConflict) {
			return err
		}
	}
}
