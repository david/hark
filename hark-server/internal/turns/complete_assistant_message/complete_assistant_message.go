package complete_assistant_message

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var (
	ErrTurnNotOpen      = errors.New("the turn is not open")
	ErrMessageCompleted = errors.New("the message is already completed")
)

type Command struct {
	completed events.AssistantMessageCompleted
}

func Parse(sessionID events.SessionID, turnID events.TurnID, messageID events.MessageID, runtimeMessageID, model string, usage events.Usage, stopReason string) (Command, error) {
	completed := events.AssistantMessageCompleted{SessionID: sessionID, TurnID: turnID, MessageID: messageID, Usage: usage}
	var errs [3]error
	completed.RuntimeMessageID, errs[0] = events.ParseRuntimeMessageID(runtimeMessageID)
	completed.Model, errs[1] = events.ParseModelName(model)
	completed.StopReason, errs[2] = events.ParseStopReason(stopReason)
	if err := errors.Join(errs[:]...); err != nil {
		return Command{}, err
	}
	return Command{completed}, nil
}

type state struct {
	turnStarted, turnEnded, completed, killed bool
}

func Decide(_ core.Actor, command Command, s state) ([]core.Event, error) {
	switch {
	case !s.turnStarted || s.turnEnded:
		return nil, ErrTurnNotOpen
	case s.killed:
		return nil, sessions.ErrKilled{SessionID: command.completed.SessionID}
	case s.completed:
		return nil, ErrMessageCompleted
	}
	return []core.Event{command.completed}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var turn [2]bool
	var completed, killed bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			return Decide(actor, command, state{turnStarted: turn[0], turnEnded: turn[1], completed: completed, killed: killed})
		},
		core.NewFact(&turn, []core.Tag{command.completed.TurnID.Tag()},
			core.On(func(t [2]bool, _ events.TurnStarted) [2]bool { t[0] = true; return t }),
			core.On(func(t [2]bool, _ events.TurnEnded) [2]bool { t[1] = true; return t }),
		),
		core.NewFact(&completed, []core.Tag{command.completed.MessageID.Tag()},
			core.On(func(bool, events.AssistantMessageCompleted) bool { return true }),
		),
		core.NewFact(&killed, []core.Tag{command.completed.SessionID.Tag()},
			core.On(func(bool, events.SessionKilled) bool { return true }),
		),
	)
}
