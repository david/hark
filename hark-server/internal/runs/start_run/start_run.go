package start_run

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/runs"
)

type Command struct {
	sessionID events.SessionID
	runID     events.RunID
	asker     events.Spawner
}

func Parse(sessionID events.SessionID, runID events.RunID, asker events.Spawner) Command {
	return Command{sessionID, runID, asker}
}

type state struct {
	waiting, turnOpen bool
	asker             runs.Asker
}

// Decide starts a run that waits, once and for all, or fails it when the session that asked for it can't act any more.
// While a turn runs it goes on waiting.
func Decide(_ core.Actor, command Command, s state) ([]core.Event, error) {
	if !s.waiting {
		return nil, nil
	}
	if asker, ok := command.asker.Session(); ok {
		if refused := s.asker.Refuse(asker); refused != nil {
			reason, err := events.NewRunError("the command never started: " + refused.Error())
			return []core.Event{events.RunEnded{
				SessionID: command.sessionID,
				RunID:     command.runID,
				ExitCode:  events.NoRunExit(),
				Error:     reason,
				Stdout:    events.NewText(""),
				Stderr:    events.NewText(""),
			}}, err
		}
	}
	if s.turnOpen {
		return nil, nil
	}
	return []core.Event{events.RunStarted{SessionID: command.sessionID, RunID: command.runID}}, nil
}

// Handle says whether it started the run, whose command the caller then has to run.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (bool, error) {
	for {
		var s state
		started := false
		facts := []core.Fact{
			core.NewFact(&s.waiting, []core.Tag{command.runID.Tag()},
				core.On(func(bool, events.RunRequested) bool { return true }),
				core.On(func(bool, events.RunStarted) bool { return false }),
				core.On(func(bool, events.RunEnded) bool { return false }),
			),
			core.NewFact(&s.turnOpen, []core.Tag{command.sessionID.Tag()},
				core.On(func(bool, events.TurnStarted) bool { return true }),
				core.On(func(bool, events.TurnEnded) bool { return false }),
			),
		}
		if asker, ok := command.asker.Session(); ok {
			facts = append(facts, runs.AskerOf(asker, &s.asker))
		}
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) {
				decided, err := Decide(actor, command, s)
				if len(decided) > 0 {
					_, started = decided[0].(events.RunStarted)
				}
				return decided, err
			},
			facts...,
		)
		if !errors.Is(err, core.ErrConflict) {
			return started && err == nil, err
		}
	}
}
