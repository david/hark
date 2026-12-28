package append_client_event

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	event events.ClientEvent
}

func Parse(sessionID events.SessionID, eventType string, payload []byte) (Command, error) {
	name, err := events.ParseClientEventName(eventType)
	if err != nil {
		return Command{}, err
	}
	parsed, err := events.ParseClientPayload(payload)
	if err != nil {
		return Command{}, err
	}
	return Command{events.ClientEvent{Name: name, SessionID: sessionID, Payload: parsed}}, nil
}

// Decide lets anyone append to any session that exists, killed or archived too: the facts are the client's own.
func Decide(_ core.Actor, command Command, exists bool) ([]core.Event, error) {
	if !exists {
		return nil, sessions.ErrNotFound{SessionID: command.event.SessionID}
	}
	return []core.Event{command.event}, nil
}

func sessionExists(id events.SessionID, exists *bool) core.Fact {
	return core.NewFact(exists, []core.Tag{id.Tag()},
		core.On(func(bool, events.SessionCreated) bool { return true }),
	)
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (int64, error) {
	for {
		var exists bool
		position, err := core.ExecuteAt(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, exists) },
			sessionExists(command.event.SessionID, &exists),
		)
		if !errors.Is(err, core.ErrConflict) {
			return position, err
		}
	}
}
