package subscribe_session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var ErrNoSubscriber = errors.New("subscribing needs a session to deliver to: run it from a session's bash, with its HARK_SESSION_TOKEN")

var ErrSelf = errors.New("a session can't subscribe to itself: its notices would start its own turns forever")

// ErrLoop is a subscription that would close a cycle: the subscriber's events already reach the session, through Chain.
type ErrLoop struct {
	Chain []events.SessionID
}

func (e ErrLoop) Error() string {
	var names []string
	for _, id := range e.Chain {
		names = append(names, id.String())
	}
	return fmt.Sprintf("subscribing to %s would close a loop: your events already reach it (%s)", e.Chain[len(e.Chain)-1], strings.Join(names, " → "))
}

type Command struct {
	sessionID  events.SessionID
	subscriber events.SessionID
	events     events.SubscribedEvents
}

// Parse takes the caller as a spawner: only a session can subscribe, since only a session can receive the notices.
func Parse(sessionID events.SessionID, caller events.Spawner, list []string) (Command, error) {
	subscriber, ok := caller.Session()
	if !ok {
		return Command{}, ErrNoSubscriber
	}
	subscribed := events.DefaultSubscribedEvents()
	if len(list) > 0 {
		var err error
		if subscribed, err = events.NewSubscribedEvents(list); err != nil {
			return Command{}, err
		}
	}
	return Command{sessionID: sessionID, subscriber: subscriber, events: subscribed}, nil
}

type status struct {
	exists, killed, archived bool
}

func sessionStatus(id events.SessionID, s *status) core.Fact {
	return core.NewFact(s, []core.Tag{id.Tag()},
		core.On(func(s status, _ events.SessionCreated) status { s.exists = true; return s }),
		core.On(func(s status, _ events.SessionKilled) status { s.killed = true; return s }),
		core.On(func(s status, _ events.SessionArchived) status { s.archived = true; return s }),
		core.On(func(s status, _ events.SessionUnarchived) status { s.archived = false; return s }),
	)
}

// graph maps a session to the sessions its events reach, and the events each one gets.
type graph map[events.SessionID]map[events.SessionID]events.SubscribedEvents

// subscriptions reads every subscription, untagged, so a subscription recorded anywhere after the read fails the append.
func subscriptions(g *graph) core.Fact {
	return core.NewFact(g, nil,
		core.On(func(g graph, e events.Subscribed) graph {
			if g == nil {
				g = graph{}
			}
			if g[e.SessionID] == nil {
				g[e.SessionID] = map[events.SessionID]events.SubscribedEvents{}
			}
			g[e.SessionID][e.Subscriber] = e.Events
			return g
		}),
		core.On(func(g graph, e events.Unsubscribed) graph {
			delete(g[e.SessionID], e.Subscriber)
			return g
		}),
	)
}

// chain is a path along which from's events reach to, or nil; breadth first, in ID order, so the answer is stable.
func (g graph) chain(from, to events.SessionID) []events.SessionID {
	previous := map[events.SessionID]events.SessionID{from: from}
	for level := []events.SessionID{from}; len(level) > 0; {
		var next []events.SessionID
		for _, id := range level {
			for _, reached := range slices.SortedFunc(maps.Keys(g[id]), func(a, b events.SessionID) int { return cmp.Compare(a.String(), b.String()) }) {
				if _, seen := previous[reached]; seen {
					continue
				}
				previous[reached] = id
				if reached == to {
					path := []events.SessionID{to}
					for at := to; at != from; at = previous[at] {
						path = append([]events.SessionID{previous[at]}, path...)
					}
					return path
				}
				next = append(next, reached)
			}
		}
		level = next
	}
	return nil
}

type facts struct {
	session, subscriber status
	subscriptions       graph
}

func Decide(_ core.Actor, command Command, state facts) ([]core.Event, error) {
	if command.subscriber == command.sessionID {
		return nil, ErrSelf
	}
	if !state.session.exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	if state.session.killed {
		return nil, sessions.ErrKilled{SessionID: command.sessionID}
	}
	if state.session.archived {
		return nil, sessions.ErrArchived{SessionID: command.sessionID}
	}
	// A killed or archived session's token is revoked only when the manager reacts, so its call can still land after.
	if state.subscriber.killed {
		return nil, sessions.ErrKilled{SessionID: command.subscriber}
	}
	if state.subscriber.archived {
		return nil, sessions.ErrArchived{SessionID: command.subscriber}
	}
	if chain := state.subscriptions.chain(command.subscriber, command.sessionID); chain != nil {
		return nil, ErrLoop{Chain: chain}
	}
	if current, ok := state.subscriptions[command.sessionID][command.subscriber]; ok && current.Equal(command.events) {
		return nil, nil
	}
	return []core.Event{events.Subscribed{SessionID: command.sessionID, Subscriber: command.subscriber, Events: command.events}}, nil
}

func loaded(command Command, state *facts) []core.Fact {
	return []core.Fact{
		sessionStatus(command.sessionID, &state.session),
		sessionStatus(command.subscriber, &state.subscriber),
		subscriptions(&state.subscriptions),
	}
}

// Handle retries a conflict: another subscription, or a kill or archive, may land between the read and the append.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (events.SubscribedEvents, error) {
	for {
		var state facts
		err := core.Execute(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, state) },
			loaded(command, &state)...,
		)
		if !errors.Is(err, core.ErrConflict) {
			return command.events, err
		}
	}
}
