package kill_session

import (
	"context"
	"errors"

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

var errTreeChanged = errors.New("a session was spawned after the tree was read")

type state struct {
	exists, killed bool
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

// Decide kills the session and every session under it, root first, then breadth first. Sessions already killed are
// skipped, so a kill is idempotent and a script racing another kill doesn't fail.
func Decide(_ core.Actor, command Command, tree []node) ([]core.Event, error) {
	if len(tree) == 0 || !tree[0].exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	known := map[events.SessionID]bool{}
	for _, n := range tree {
		known[n.id] = true
	}
	var killed []core.Event
	for _, n := range tree {
		for _, child := range n.children {
			if !known[child] {
				return nil, errTreeChanged
			}
		}
		if !n.killed {
			killed = append(killed, events.SessionKilled{SessionID: n.id})
		}
	}
	return killed, nil
}

// Handle reads the tree, then kills it with a condition on each node and its children; a session killed or spawned
// in between makes it read the tree again. It returns the sessions this call killed.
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
		killed := []events.SessionID{}
		for _, e := range decided {
			killed = append(killed, e.(events.SessionKilled).SessionID)
		}
		return killed, nil
	}
}
