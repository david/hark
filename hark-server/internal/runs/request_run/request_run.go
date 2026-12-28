package request_run

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/runs"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	requested events.RunRequested
	asker     events.Spawner
}

// Parse takes the session whose turn the command waits for, and the session that asks, if one does.
func Parse(sessionID events.SessionID, runID events.RunID, after string, hold bool, words []string, cwd events.Dir, asker events.Spawner) (Command, error) {
	requested := events.RunRequested{SessionID: sessionID, RunID: runID, HoldNextTurn: events.NewHold(hold), Cwd: cwd}
	var errs [2]error
	requested.After, errs[0] = events.ParseRunMoment(after)
	requested.Command, errs[1] = events.NewRunCommand(words)
	return Command{requested, asker}, errors.Join(errs[:]...)
}

type facts struct {
	exists        bool
	session, asks runs.Asker
}

func Decide(_ core.Actor, command Command, state facts) ([]core.Event, error) {
	id := command.requested.SessionID
	if !state.exists {
		return nil, sessions.ErrNotFound{SessionID: id}
	}
	if err := state.session.Refuse(id); err != nil {
		return nil, err
	}
	// A killed or archived session's token is revoked only when the manager reacts, so its call can still land after.
	if asker, ok := command.asker.Session(); ok {
		if err := state.asks.Refuse(asker); err != nil {
			return nil, err
		}
	}
	return []core.Event{command.requested}, nil
}

// Handle records the request and returns its position; the process manager starts the command once no turn runs.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (int64, error) {
	id := command.requested.SessionID
	for {
		var state facts
		loaded := []core.Fact{
			core.NewFact(&state.exists, []core.Tag{id.Tag()}, core.On(func(bool, events.SessionCreated) bool { return true })),
			runs.AskerOf(id, &state.session),
		}
		if asker, ok := command.asker.Session(); ok {
			loaded = append(loaded, runs.AskerOf(asker, &state.asks))
		}
		position, err := core.ExecuteAt(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, state) },
			loaded...,
		)
		if !errors.Is(err, core.ErrConflict) {
			return position, err
		}
	}
}
