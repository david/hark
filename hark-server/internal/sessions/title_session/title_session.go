package title_session

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	sessionID events.SessionID
	title     events.SessionTitle
}

func Parse(sessionID events.SessionID, title string) (Command, error) {
	parsed, err := events.ParseSessionTitle(title)
	if err != nil {
		return Command{}, err
	}
	return Command{sessionID, parsed}, nil
}

func (c Command) Title() events.SessionTitle {
	return c.title
}

// Decide records the title even when it is the current one: who set it is part of the fact.
func Decide(_ core.Actor, command Command, exists bool) ([]core.Event, error) {
	if !exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	return []core.Event{events.SessionTitled{SessionID: command.sessionID, Title: command.title}}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	for {
		var exists bool
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, exists) },
			core.NewFact(&exists, []core.Tag{command.sessionID.Tag()},
				core.On(func(bool, events.SessionCreated) bool { return true }),
			),
		)
		if !errors.Is(err, core.ErrConflict) {
			return err
		}
	}
}
