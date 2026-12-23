package start_turn

import (
	"context"

	"hark/core"
	"hark/events"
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
	var state session
	var started Started
	err := core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			started = Started{Number: state.turns + 1, Messages: state.pending, Lost: state.lost}
			return Decide(actor, command, state)
		},
		sessionState(command.sessionID, &state),
	)
	return started, err
}
