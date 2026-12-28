package sessions

import (
	"context"
	"fmt"
	"slices"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

type ErrNotFound struct {
	SessionID events.SessionID
}

func (e ErrNotFound) Error() string {
	return fmt.Sprintf("session %s not found", e.SessionID)
}

type ErrKilled struct {
	SessionID events.SessionID
}

func (e ErrKilled) Error() string {
	return fmt.Sprintf("session %s is killed", e.SessionID)
}

type ErrArchived struct {
	SessionID events.SessionID
}

func (e ErrArchived) Error() string {
	return fmt.Sprintf("session %s is archived", e.SessionID)
}

func MustExist(ctx context.Context, store *core.EventStore, id events.SessionID) error {
	var exists bool
	err := core.Load(ctx, store, core.NewFact(&exists, []core.Tag{id.Tag()},
		core.On(func(bool, events.SessionCreated) bool { return true }),
	))
	if err == nil && !exists {
		return ErrNotFound{id}
	}
	return err
}

// Tree lists root and every session it spawned, directly or not: root first, then breadth first, one read per level.
func Tree(ctx context.Context, store *core.EventStore, root events.SessionID) ([]events.SessionID, error) {
	tree := []events.SessionID{root}
	for level := tree; len(level) > 0; {
		children := make([][]events.SessionID, len(level))
		var facts []core.Fact
		for i, id := range level {
			facts = append(facts, Children(id, &children[i]))
		}
		if err := core.Load(ctx, store, facts...); err != nil {
			return nil, err
		}
		level = slices.Concat(children...)
		tree = append(tree, level...)
	}
	return tree, nil
}

// Children holds the sessions id spawned, from the session-created events tagged with it.
func Children(id events.SessionID, children *[]events.SessionID) core.Fact {
	return core.NewFact(children, []core.Tag{id.RoleTag("spawnedBy")},
		core.On(func(children []events.SessionID, e events.SessionCreated) []events.SessionID {
			return append(children, e.SessionID)
		}),
	)
}

type Status struct {
	running, killed, archived bool
}

func (s Status) TurnStarted() Status {
	s.running = true
	return s
}

func (s Status) TurnEnded() Status {
	s.running = false
	return s
}

func (s Status) Killed() Status {
	s.killed = true
	return s
}

func (s Status) Archived() Status {
	s.archived = true
	return s
}

func (s Status) Unarchived() Status {
	s.archived = false
	return s
}

func (s Status) IsArchived() bool {
	return s.archived
}

func (s Status) String() string {
	if s.killed {
		return "killed"
	}
	if s.archived {
		return "archived"
	}
	if s.running {
		return "running"
	}
	return "idle"
}

func (s Status) MarshalText() ([]byte, error) {
	return []byte(s.String()), nil
}
