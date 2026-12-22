package request_compaction

import (
	"context"
	"errors"
	"fmt"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

type ErrCompacting struct {
	SessionID events.SessionID
}

func (e ErrCompacting) Error() string {
	return fmt.Sprintf("session %s is already being compacted", e.SessionID)
}

type ErrUnsupported struct {
	Runtime events.RuntimeName
}

func (e ErrUnsupported) Error() string {
	return fmt.Sprintf("the %s runtime can't compact a session", e.Runtime)
}

type Command struct {
	sessionID events.SessionID
	supported func(events.RuntimeName) bool
}

func Parse(sessionID events.SessionID, supported func(events.RuntimeName) bool) Command {
	return Command{sessionID, supported}
}

type state struct {
	exists, killed, archived bool
	runtime                  events.RuntimeName
}

func sessionState(id events.SessionID, value *state) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.On(func(s state, e events.SessionCreated) state { s.exists, s.runtime = true, e.Runtime; return s }),
		core.On(func(s state, _ events.SessionKilled) state { s.killed = true; return s }),
		core.On(func(s state, _ events.SessionArchived) state { s.archived = true; return s }),
		core.On(func(s state, _ events.SessionUnarchived) state { s.archived = false; return s }),
	)
}

// Decide takes a request while a turn runs whatever came before it: what there is to compact is known once it ends.
func Decide(_ core.Actor, command Command, s state, compaction sessions.Compaction) ([]core.Event, error) {
	id := command.sessionID
	switch {
	case !s.exists:
		return nil, sessions.ErrNotFound{SessionID: id}
	case s.killed:
		return nil, sessions.ErrKilled{SessionID: id}
	case s.archived:
		return nil, sessions.ErrArchived{SessionID: id}
	case !command.supported(s.runtime):
		return nil, ErrUnsupported{s.runtime}
	case compaction.Open():
		return nil, ErrCompacting{id}
	}
	if !compaction.TurnOpen() {
		if _, err := compaction.CoversTo(id); err != nil {
			return nil, err
		}
	}
	return []core.Event{events.CompactionRequested{SessionID: id}}, nil
}

// Handle records the request and returns its position; the process manager starts the compaction once no turn runs.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (int64, error) {
	for {
		var s state
		var compaction sessions.Compaction
		position, err := core.ExecuteAt(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, s, compaction) },
			sessionState(command.sessionID, &s),
			sessions.CompactionOf(command.sessionID, &compaction),
		)
		if !errors.Is(err, core.ErrConflict) {
			return position, err
		}
	}
}
