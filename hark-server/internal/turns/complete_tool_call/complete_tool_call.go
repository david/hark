package complete_tool_call

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

var (
	ErrTurnNotOpen  = errors.New("the turn is not open")
	ErrUnknownCall  = errors.New("the tool call was never requested")
	ErrCallFinished = errors.New("the tool call already completed")
)

type Command struct {
	result events.ToolCallCompleted
}

func Parse(sessionID events.SessionID, turnID events.TurnID, toolCallID events.ToolCallID, exitCode int, stdout, stderr string) (Command, error) {
	code, err := events.NewExitCode(exitCode)
	if err != nil {
		return Command{}, err
	}
	return Command{events.ToolCallCompleted{
		SessionID:  sessionID,
		TurnID:     turnID,
		ToolCallID: toolCallID,
		ExitCode:   code,
		Stdout:     events.NewText(stdout),
		Stderr:     events.NewText(stderr),
	}}, nil
}

type call struct {
	turnOpen             bool
	requested, completed bool
}

type callProgress struct {
	requested, completed bool
}

func turnOpen(id events.TurnID, open *bool) core.Fact {
	return core.NewFact(open, []core.Tag{id.Tag()},
		core.On(func(bool, events.TurnStarted) bool { return true }),
		core.On(func(bool, events.TurnEnded) bool { return false }),
	)
}

func callState(id events.ToolCallID, state *callProgress) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(c callProgress, _ events.ToolCallRequested) callProgress { c.requested = true; return c }),
		core.On(func(c callProgress, _ events.ToolCallCompleted) callProgress { c.completed = true; return c }),
	)
}

func Decide(_ core.Actor, command Command, state call) ([]core.Event, error) {
	switch {
	case !state.turnOpen:
		return nil, ErrTurnNotOpen
	case !state.requested:
		return nil, ErrUnknownCall
	case state.completed:
		return nil, ErrCallFinished
	}
	return []core.Event{command.result}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var open bool
	var progress callProgress
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			return Decide(actor, command, call{open, progress.requested, progress.completed})
		},
		turnOpen(command.result.TurnID, &open),
		callState(command.result.ToolCallID, &progress),
	)
}
