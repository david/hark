package bind_runtime_session

import (
	"context"
	"errors"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

var ErrTurnNotOpen = errors.New("the turn is not open")

type Command struct {
	bound events.RuntimeSessionBound
}

func Parse(sessionID events.SessionID, turnID events.TurnID, runtimeSessionID, start string) (Command, error) {
	bound := events.RuntimeSessionBound{SessionID: sessionID, TurnID: turnID}
	var errs [2]error
	bound.RuntimeSessionID, errs[0] = events.ParseRuntimeSessionID(runtimeSessionID)
	bound.Start, errs[1] = events.ParseSessionStart(start)
	if err := errors.Join(errs[:]...); err != nil {
		return Command{}, err
	}
	return Command{bound}, nil
}

func Decide(_ core.Actor, command Command, turnStarted, turnEnded, killed bool) ([]core.Event, error) {
	switch {
	case !turnStarted || turnEnded:
		return nil, ErrTurnNotOpen
	case killed:
		return nil, sessions.ErrKilled{SessionID: command.bound.SessionID}
	}
	return []core.Event{command.bound}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var turn [2]bool
	var killed bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, turn[0], turn[1], killed) },
		core.NewFact(&turn, []core.Tag{command.bound.TurnID.Tag()},
			core.On(func(t [2]bool, _ events.TurnStarted) [2]bool { t[0] = true; return t }),
			core.On(func(t [2]bool, _ events.TurnEnded) [2]bool { t[1] = true; return t }),
		),
		core.NewFact(&killed, []core.Tag{command.bound.SessionID.Tag()},
			core.On(func(bool, events.SessionKilled) bool { return true }),
		),
	)
}
