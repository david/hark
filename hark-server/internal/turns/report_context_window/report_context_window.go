package report_context_window

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var ErrTurnNotOpen = errors.New("the turn is not open")

type Command struct {
	reported events.ContextWindowReported
}

func Parse(sessionID events.SessionID, turnID events.TurnID, model string, contextWindow int64) (Command, error) {
	reported := events.ContextWindowReported{SessionID: sessionID, TurnID: turnID}
	var errs [2]error
	reported.Model, errs[0] = events.ParseModelName(model)
	reported.ContextWindow, errs[1] = events.NewTokenLimit(contextWindow)
	if err := errors.Join(errs[:]...); err != nil {
		return Command{}, err
	}
	return Command{reported}, nil
}

func Decide(_ core.Actor, command Command, turnStarted, turnEnded, killed bool) ([]core.Event, error) {
	switch {
	case !turnStarted || turnEnded:
		return nil, ErrTurnNotOpen
	case killed:
		return nil, sessions.ErrKilled{SessionID: command.reported.SessionID}
	}
	return []core.Event{command.reported}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var turn [2]bool
	var killed bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, turn[0], turn[1], killed) },
		core.NewFact(&turn, []core.Tag{command.reported.TurnID.Tag()},
			core.On(func(t [2]bool, _ events.TurnStarted) [2]bool { t[0] = true; return t }),
			core.On(func(t [2]bool, _ events.TurnEnded) [2]bool { t[1] = true; return t }),
		),
		core.NewFact(&killed, []core.Tag{command.reported.SessionID.Tag()},
			core.On(func(bool, events.SessionKilled) bool { return true }),
		),
	)
}
