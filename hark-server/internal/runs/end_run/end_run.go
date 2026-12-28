package end_run

import (
	"context"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

// Outcome is what the command exited with and printed, or the error that kept it from exiting by itself.
type Outcome struct {
	ExitCode       int
	Stdout, Stderr string
	Error          string
}

type Command struct {
	ended events.RunEnded
}

func Parse(sessionID events.SessionID, runID events.RunID, outcome Outcome) (Command, error) {
	ended := events.RunEnded{
		SessionID: sessionID,
		RunID:     runID,
		ExitCode:  events.NoRunExit(),
		Error:     events.NoRunError(),
		Stdout:    events.NewText(outcome.Stdout),
		Stderr:    events.NewText(outcome.Stderr),
	}
	var err error
	if outcome.Error != "" {
		ended.Error, err = events.NewRunError(outcome.Error)
		return Command{ended}, err
	}
	code, err := events.NewExitCode(outcome.ExitCode)
	ended.ExitCode = events.RunExited(code)
	return Command{ended}, err
}

// Decide ends a run once. With none running it records nothing.
func Decide(_ core.Actor, command Command, running bool) ([]core.Event, error) {
	if !running {
		return nil, nil
	}
	return []core.Event{command.ended}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var running bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, running) },
		core.NewFact(&running, []core.Tag{command.ended.RunID.Tag()},
			core.On(func(bool, events.RunStarted) bool { return true }),
			core.On(func(bool, events.RunEnded) bool { return false }),
		),
	)
}
