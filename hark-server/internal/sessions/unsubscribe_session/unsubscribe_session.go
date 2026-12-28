package unsubscribe_session

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
	"github.com/david/hark/hark-server/internal/sessions/subscribe_session"
)

type Command struct {
	sessionID  events.SessionID
	subscriber events.SessionID
}

func Parse(sessionID events.SessionID, caller events.Spawner) (Command, error) {
	subscriber, ok := caller.Session()
	if !ok {
		return Command{}, subscribe_session.ErrNoSubscriber
	}
	return Command{sessionID: sessionID, subscriber: subscriber}, nil
}

type facts struct {
	exists, subscribed bool
}

func sessionExists(id events.SessionID, exists *bool) core.Fact {
	return core.NewFact(exists, []core.Tag{id.Tag()},
		core.On(func(bool, events.SessionCreated) bool { return true }),
	)
}

func subscription(command Command, subscribed *bool) core.Fact {
	return core.NewFact(subscribed, []core.Tag{command.sessionID.Tag(), command.subscriber.RoleTag("subscriber")},
		core.On(func(bool, events.Subscribed) bool { return true }),
		core.On(func(bool, events.Unsubscribed) bool { return false }),
	)
}

func Decide(_ core.Actor, command Command, state facts) ([]core.Event, error) {
	if !state.exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	if !state.subscribed {
		return nil, nil
	}
	return []core.Event{events.Unsubscribed{SessionID: command.sessionID, Subscriber: command.subscriber}}, nil
}

// Handle reports whether this call ended a subscription.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (bool, error) {
	for {
		var state facts
		var decided []core.Event
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) {
				var err error
				decided, err = Decide(actor, command, state)
				return decided, err
			},
			sessionExists(command.sessionID, &state.exists),
			subscription(command, &state.subscribed),
		)
		if !errors.Is(err, core.ErrConflict) {
			return err == nil && len(decided) > 0, err
		}
	}
}
