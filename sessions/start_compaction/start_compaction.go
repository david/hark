package start_compaction

import (
	"context"
	"errors"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

const (
	killedBefore   = "the session was killed before the compaction started"
	archivedBefore = "the session was archived before the compaction started"
)

type Command struct {
	sessionID events.SessionID
}

func Parse(sessionID events.SessionID) Command {
	return Command{sessionID}
}

type state struct {
	killed, archived bool
}

// Decide starts the compaction that waits, or fails it when it never can start. While a turn runs it goes on waiting.
func Decide(_ core.Actor, command Command, s state, compaction sessions.Compaction) ([]core.Event, error) {
	id := command.sessionID
	switch {
	case !compaction.Waiting():
		return nil, nil
	case s.killed:
		return failed(id, killedBefore)
	case s.archived:
		return failed(id, archivedBefore)
	case compaction.TurnOpen():
		return nil, nil
	}
	covers, err := compaction.CoversTo(id)
	if err != nil {
		return failed(id, err.Error())
	}
	return []core.Event{events.CompactionStarted{SessionID: id, CoversTo: covers}}, nil
}

func failed(id events.SessionID, reason string) ([]core.Event, error) {
	parsed, err := events.ParseCompactionError(reason)
	return []core.Event{events.CompactionFailed{SessionID: id, Error: parsed}}, err
}

// Handle says whether it started the compaction, which the caller then has to run.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (bool, error) {
	for {
		var s state
		var compaction sessions.Compaction
		started := false
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) {
				decided, err := Decide(actor, command, s, compaction)
				if len(decided) > 0 {
					_, started = decided[0].(events.CompactionStarted)
				}
				return decided, err
			},
			core.NewFact(&s, []core.Tag{command.sessionID.Tag()},
				core.On(func(s state, _ events.SessionKilled) state { s.killed = true; return s }),
				core.On(func(s state, _ events.SessionArchived) state { s.archived = true; return s }),
				core.On(func(s state, _ events.SessionUnarchived) state { s.archived = false; return s }),
			),
			sessions.CompactionOf(command.sessionID, &compaction),
		)
		if !errors.Is(err, core.ErrConflict) {
			return started && err == nil, err
		}
	}
}
