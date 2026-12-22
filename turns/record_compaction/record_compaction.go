package record_compaction

import (
	"context"
	"errors"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

var ErrTurnNotOpen = errors.New("the turn is not open")

type Command struct {
	compacted events.SessionCompacted
	turnID    events.TurnID
}

func Parse(sessionID events.SessionID, turnID events.TurnID, trigger string, preTokens int64) (Command, error) {
	compacted := events.SessionCompacted{SessionID: sessionID, TurnID: events.CompactedInTurn(turnID), Fork: events.NoCompactionFork()}
	var errs [2]error
	compacted.Trigger, errs[0] = events.ParseCompactionTrigger(trigger)
	compacted.PreTokens, errs[1] = events.NewCount(preTokens)
	if err := errors.Join(errs[:]...); err != nil {
		return Command{}, err
	}
	return Command{compacted, turnID}, nil
}

func Decide(_ core.Actor, command Command, turnStarted, turnEnded, killed bool) ([]core.Event, error) {
	switch {
	case !turnStarted || turnEnded:
		return nil, ErrTurnNotOpen
	case killed:
		return nil, sessions.ErrKilled{SessionID: command.compacted.SessionID}
	}
	return []core.Event{command.compacted}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var turn [2]bool
	var killed bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, turn[0], turn[1], killed) },
		core.NewFact(&turn, []core.Tag{command.turnID.Tag()},
			core.On(func(t [2]bool, _ events.TurnStarted) [2]bool { t[0] = true; return t }),
			core.On(func(t [2]bool, _ events.TurnEnded) [2]bool { t[1] = true; return t }),
		),
		core.NewFact(&killed, []core.Tag{command.compacted.SessionID.Tag()},
			core.On(func(bool, events.SessionKilled) bool { return true }),
		),
	)
}
