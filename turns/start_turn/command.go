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

type Started struct {
	Number   int
	Messages []events.MessageReceived
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (Started, error) {
	var state session
	var started Started
	err := core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			started = Started{Number: state.turns + 1, Messages: state.pending}
			return Decide(actor, command, state)
		},
		sessionState(command.sessionID, &state),
	)
	return started, err
}
