package request_tool_call

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var ErrTurnNotOpen = errors.New("the turn is not open")

type Command struct {
	call events.ToolCallRequested
}

func Parse(sessionID events.SessionID, turnID events.TurnID, toolCallID, command, description string, env map[string]string, stdin string) (Command, error) {
	call := events.ToolCallRequested{SessionID: sessionID, TurnID: turnID, Stdin: events.NewText(stdin)}
	var err error
	if call.ToolCallID, err = events.ParseToolCallID(toolCallID); err != nil {
		return Command{}, err
	}
	if call.Command, err = events.ParseCommand(command); err != nil {
		return Command{}, err
	}
	if call.Description, err = events.ParseDescription(description); err != nil {
		return Command{}, err
	}
	if call.Env, err = events.NewEnv(env); err != nil {
		return Command{}, err
	}
	return Command{call}, nil
}

type turn struct {
	started, ended, killed bool
}

func turnState(id events.TurnID, state *turn) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(t turn, _ events.TurnStarted) turn { t.started = true; return t }),
		core.On(func(t turn, _ events.TurnEnded) turn { t.ended = true; return t }),
	)
}

func sessionKilled(id events.SessionID, killed *bool) core.Fact {
	return core.NewFact(killed, []core.Tag{id.Tag()},
		core.On(func(bool, events.SessionKilled) bool { return true }),
	)
}

func Decide(_ core.Actor, command Command, state turn) ([]core.Event, error) {
	switch {
	case !state.started || state.ended:
		return nil, ErrTurnNotOpen
	case state.killed:
		return nil, sessions.ErrKilled{SessionID: command.call.SessionID}
	}
	return []core.Event{command.call}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var state turn
	var killed bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			state.killed = killed
			return Decide(actor, command, state)
		},
		turnState(command.call.TurnID, &state),
		sessionKilled(command.call.SessionID, &killed),
	)
}
