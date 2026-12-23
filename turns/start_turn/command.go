package start_turn

import (
	"context"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

type Command struct {
	sessionID events.SessionID
	turnID    events.TurnID
}

func Parse(sessionID events.SessionID, turnID string) (Command, error) {
	id, err := events.ParseTurnID(turnID)
	return Command{sessionID: sessionID, turnID: id}, err
}

// Started is the turn, and the ones just before it that the runtime isn't known to have received, oldest first: a turn
// that it received told it of all that were lost before.
type Started struct {
	Number   int
	Messages []events.MessageReceived
	Lost     []Turn
}

type Turn struct {
	Number   int
	Reason   events.TurnEndReason
	Messages []events.MessageReceived
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (Started, error) {
	history, err := sessions.HistoryOf(ctx, store, command.sessionID)
	if err != nil {
		return Started{}, err
	}
	var inherited, state session
	if err := history.Inherited().Load(ctx, store, sessionState(nil, &inherited)); err != nil {
		return Started{}, err
	}
	var started Started
	err = core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			started = state.start(inherited)
			return Decide(actor, command, state)
		},
		sessionState([]core.Tag{command.sessionID.Tag()}, &state),
	)
	return started, err
}
