package sessions

import (
	"context"
	"slices"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

// History is all that happened in a session's conversation: for a fork, what happened in the session it was forked
// from, up to the fork point, and so on back, then its own events. A message that waited for a turn at a fork point
// belongs to the original alone, so the fork's history leaves it out, with every event about it.
type History struct {
	ranges []historyRange
	// waiting has the tags of the messages that waited at a fork point.
	waiting map[string]bool
}

// historyRange is a session's events up to a position, or all of them when until is 0.
type historyRange struct {
	session events.SessionID
	until   int64
}

// HistoryOf finds the ranges of the session's history. What a fork inherited never changes, so only the session's own
// events can be appended to it later.
func HistoryOf(ctx context.Context, store *core.EventStore, id events.SessionID) (History, error) {
	var h History
	for next := (historyRange{session: id}); ; {
		var created *events.SessionCreated
		err := core.Load(ctx, store, core.NewFact(&created, []core.Tag{next.session.Tag()},
			core.On(func(_ *events.SessionCreated, e events.SessionCreated) *events.SessionCreated { return &e }),
		))
		if err != nil {
			return History{}, err
		}
		if created == nil {
			return History{}, ErrNotFound{next.session}
		}
		h.ranges = append(h.ranges, next)
		origin, forked := created.ForkedFrom.Session()
		if !forked {
			break
		}
		next = historyRange{session: origin, until: created.ForkedFrom.Position()}
	}
	slices.Reverse(h.ranges)
	// Each session's turns start only with its own messages, so one read of them all judges each session by its own.
	err := h.Inherited().Load(ctx, store, core.NewFact(&h.waiting, nil,
		core.On(func(waiting map[string]bool, e events.MessageReceived) map[string]bool {
			if waiting == nil {
				waiting = map[string]bool{}
			}
			waiting[e.MessageID.Tag().String()] = true
			return waiting
		}),
		core.On(func(waiting map[string]bool, e events.TurnStarted) map[string]bool {
			for _, id := range e.MessageIDs.IDs() {
				delete(waiting, id.Tag().String())
			}
			return waiting
		}),
	))
	return h, err
}

// Inherited is the history without the session's own events: empty unless it is a fork.
func (h History) Inherited() History {
	return History{ranges: h.ranges[:len(h.ranges)-1], waiting: h.waiting}
}

// Query matches the history's events of the types, or of every type when there are none. It still matches those that
// Includes refuses.
func (h History) Query(types ...string) core.Query {
	var query core.Query
	for _, r := range h.ranges {
		query = append(query, core.QueryItem{Tags: []string{r.session.Tag().String()}, Types: types, Until: r.until})
	}
	return query
}

// Includes says whether an event that Query matched belongs to the history.
func (h History) Includes(event core.StoredEvent) bool {
	return !slices.ContainsFunc(event.Tags, func(tag string) bool { return h.waiting[tag] })
}

func (h History) Read(ctx context.Context, store *core.EventStore, types ...string) ([]core.StoredEvent, error) {
	read, _, err := store.Read(ctx, h.Query(types...), 0, 0)
	return slices.DeleteFunc(read, func(event core.StoredEvent) bool { return !h.Includes(event) }), err
}

// Load loads facts from the history. They have no tags, as its events are those of several sessions.
func (h History) Load(ctx context.Context, store *core.EventStore, facts ...core.Fact) error {
	history, err := h.Read(ctx, store, core.Types(facts...)...)
	if err != nil {
		return err
	}
	return core.Fold(history, facts...)
}
