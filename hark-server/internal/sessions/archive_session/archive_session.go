package archive_session

import (
	"context"
	"errors"
	"fmt"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	sessionID events.SessionID
}

func Parse(sessionID events.SessionID) Command {
	return Command{sessionID}
}

type ErrRunning struct {
	SessionID events.SessionID
}

func (e ErrRunning) Error() string {
	return fmt.Sprintf("session %s is running; interrupt it first, or kill it", e.SessionID)
}

type ErrPending struct {
	SessionID events.SessionID
}

func (e ErrPending) Error() string {
	return fmt.Sprintf("session %s has messages waiting for its next turn; let it answer them, or kill it", e.SessionID)
}

var errTreeChanged = errors.New("a session was spawned after the tree was read")

type state struct {
	exists, killed, archived, running bool
	pending                           int
}

type node struct {
	id events.SessionID
	state
	children []events.SessionID
}

func nodeFacts(tree []node) []core.Fact {
	var facts []core.Fact
	for i := range tree {
		n := &tree[i]
		facts = append(facts,
			core.NewFact(&n.state, []core.Tag{n.id.Tag()},
				core.On(func(s state, _ events.SessionCreated) state { s.exists = true; return s }),
				core.On(func(s state, _ events.SessionKilled) state { s.killed = true; return s }),
				core.On(func(s state, _ events.SessionArchived) state { s.archived = true; return s }),
				core.On(func(s state, _ events.SessionUnarchived) state { s.archived = false; return s }),
				core.On(func(s state, _ events.MessageReceived) state { s.pending++; return s }),
				core.On(func(s state, e events.TurnStarted) state {
					s.pending -= len(e.MessageIDs.IDs())
					s.running = true
					return s
				}),
				core.On(func(s state, _ events.TurnEnded) state { s.running = false; return s }),
			),
			sessions.Children(n.id, &n.children),
		)
	}
	return facts
}

func newTree(ids []events.SessionID) []node {
	tree := make([]node, len(ids))
	for i, id := range ids {
		tree[i].id = id
	}
	return tree
}

// Decide archives the session and every session under it, root first, then breadth first. A running session, or one
// with messages waiting, refuses the whole archive; a killed one is only hidden. Sessions already archived are skipped.
// A session archiving itself isn't refused for its own turn, the one making the call: that turn runs on to its end.
func Decide(actor core.Actor, command Command, tree []node) ([]core.Event, error) {
	if len(tree) == 0 || !tree[0].exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	known := map[events.SessionID]bool{}
	for _, n := range tree {
		known[n.id] = true
	}
	var archived []core.Event
	for _, n := range tree {
		for _, child := range n.children {
			if !known[child] {
				return nil, errTreeChanged
			}
		}
		if n.archived {
			continue
		}
		if !n.killed && n.running && !(n.id == command.sessionID && actor == n.id.Actor()) {
			return nil, ErrRunning{n.id}
		}
		if !n.killed && n.pending > 0 {
			return nil, ErrPending{n.id}
		}
		archived = append(archived, events.SessionArchived{SessionID: n.id})
	}
	return archived, nil
}

// Handle reads the tree, then archives it with a condition on each node and its children; a turn started or a session
// spawned in between makes it read the tree again. It returns the sessions this call archived.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) ([]events.SessionID, error) {
	for {
		ids, err := sessions.Tree(ctx, store, command.sessionID)
		if err != nil {
			return nil, err
		}
		tree := newTree(ids)
		var decided []core.Event
		err = core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) {
				var err error
				decided, err = Decide(actor, command, tree)
				return decided, err
			},
			nodeFacts(tree)...,
		)
		if errors.Is(err, core.ErrConflict) || errors.Is(err, errTreeChanged) {
			continue
		}
		if err != nil {
			return nil, err
		}
		archived := []events.SessionID{}
		for _, e := range decided {
			archived = append(archived, e.(events.SessionArchived).SessionID)
		}
		return archived, nil
	}
}
