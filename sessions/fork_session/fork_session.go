package fork_session

import (
	"context"
	"errors"
	"fmt"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

type Command struct {
	sessionID events.SessionID
	original  events.SessionID
	title     *events.SessionTitle
	creator   events.Spawner
}

// Parse takes the new session's ID, the session to fork, the new one's title, if any, and the session that asks.
func Parse(sessionID string, original events.SessionID, title string, creator events.Spawner) (Command, error) {
	id, err := events.ParseSessionID(sessionID)
	if err != nil {
		return Command{}, err
	}
	command := Command{sessionID: id, original: original, creator: creator}
	if title != "" {
		parsed, err := events.ParseSessionTitle(title)
		if err != nil {
			return Command{}, err
		}
		command.title = &parsed
	}
	return command, nil
}

type ErrRunning struct {
	SessionID events.SessionID
	// Self is set when the session asked for the fork itself, from its running turn.
	Self bool
}

func (e ErrRunning) Error() string {
	if e.Self {
		return fmt.Sprintf("session %s can't fork itself yet: a fork starts from a finished turn, and the turn running this command isn't finished; hark run can fork it once it is", e.SessionID)
	}
	return fmt.Sprintf("session %s is running: a fork starts from a finished turn; wait for its turn to end, or interrupt it first", e.SessionID)
}

type status struct {
	killed, archived bool
}

func statusOf(id events.SessionID, value *status) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.On(func(s status, _ events.SessionKilled) status { s.killed = true; return s }),
		core.On(func(s status, _ events.SessionArchived) status { s.archived = true; return s }),
		core.On(func(s status, _ events.SessionUnarchived) status { s.archived = false; return s }),
	)
}

func (s status) refuse(id events.SessionID) error {
	switch {
	case s.killed:
		return sessions.ErrKilled{SessionID: id}
	case s.archived:
		return sessions.ErrArchived{SessionID: id}
	}
	return nil
}

type original struct {
	created *events.SessionCreated
	script  *events.Script
	running bool
	context sessions.SettledContext
	// position is the latest event that the fork has too: no waiting message, nor what was loaded to tell of in one.
	position int64
}

func originalState(id events.SessionID, value *original) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.OnPosition(func(o original, e events.SessionCreated, position int64) original {
			o.created, o.position = &e, position
			return o
		}),
		core.OnPosition(func(o original, e events.ScriptAttached, position int64) original {
			o.script, o.position = &e.Script, position
			return o
		}),
		core.On(func(o original, e events.ContextLoaded) original { o.context = o.context.Loaded(e); return o }),
		core.OnPosition(func(o original, _ events.TurnStarted, position int64) original {
			o.context, o.running, o.position = o.context.Settle(), true, position
			return o
		}),
		core.OnPosition(func(o original, _ events.TurnEnded, position int64) original {
			o.context, o.running, o.position = o.context.Settle(), false, position
			return o
		}),
		// A compacted copy that waits, or a replaced context, is what the fork starts from too.
		core.OnPosition(func(o original, _ events.SessionCompacted, position int64) original {
			o.position = position
			return o
		}),
		core.OnPosition(func(o original, _ events.ContextReplaced, position int64) original {
			o.position = position
			return o
		}),
	)
}

type facts struct {
	original         original
	status, creators status
}

func Decide(_ core.Actor, command Command, state facts) ([]core.Event, error) {
	id := command.original
	creator, spawned := command.creator.Session()
	if spawned {
		// A killed or archived session's token is revoked only when the manager reacts, so its call can still land after.
		if err := state.creators.refuse(creator); err != nil {
			return nil, err
		}
	}
	created := state.original.created
	if created == nil {
		return nil, sessions.ErrNotFound{SessionID: id}
	}
	if err := state.status.refuse(id); err != nil {
		return nil, err
	}
	if state.original.running {
		return nil, ErrRunning{SessionID: id, Self: spawned && creator == id}
	}
	point, err := events.ForkedAt(id, state.original.position)
	if err != nil {
		return nil, err
	}
	fork := *created
	fork.SessionID, fork.SpawnedBy, fork.ForkedFrom = command.sessionID, command.creator, point
	forked := []core.Event{fork}
	if command.title != nil {
		forked = append(forked, events.SessionTitled{SessionID: command.sessionID, Title: *command.title})
	}
	if spawned {
		forked = append(forked, events.Subscribed{SessionID: command.sessionID, Subscriber: creator, Events: events.DefaultSubscribedEvents()})
	}
	loaded, err := state.original.context.Context().Event(command.sessionID)
	if err != nil {
		return nil, err
	}
	forked = append(forked, loaded)
	if state.original.script != nil {
		forked = append(forked, events.ScriptAttached{SessionID: command.sessionID, Script: *state.original.script})
	}
	return forked, nil
}

// Handle returns where the session was forked. A turn that starts between the read and the append is a conflict, and
// the retry refuses; one that starts later finds the fork, and leaves the runtime session they share as it is.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (events.ForkPoint, error) {
	for {
		var state facts
		var point events.ForkPoint
		loaded := []core.Fact{originalState(command.original, &state.original), statusOf(command.original, &state.status)}
		if creator, ok := command.creator.Session(); ok {
			loaded = append(loaded, statusOf(creator, &state.creators))
		}
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) {
				forked, err := Decide(actor, command, state)
				if err == nil {
					point = forked[0].(events.SessionCreated).ForkedFrom
				}
				return forked, err
			},
			loaded...,
		)
		if !errors.Is(err, core.ErrConflict) {
			return point, err
		}
	}
}
