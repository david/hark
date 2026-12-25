package sessions

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"hark/core"
	"hark/events"
)

// Binding is the runtime session that a session's turns run on, and what is to become it.
type Binding struct {
	// Current is the runtime session the model is known to have the conversation in, if any.
	Current *Target
	// Waiting takes over at the next turn. It waits until a turn on it was surely received, as the text its first prompt
	// begins with may else be lost with the prompt.
	Waiting *Target
	// opening is the latest one bound, while no turn on it was surely received.
	opening *opening
	// received is the end of the latest turn that the runtime surely received.
	received int64
	// compactionCovers is what the latest compaction to start covers.
	compactionCovers events.LogPosition
	// forked is set for a fork, whose first prompt always begins with a note.
	forked bool
	// next is a context replaced while a turn runs: that turn neither starts on it nor uses it up.
	turnOpen bool
	next     *Target
}

// Target is a runtime session, and the position from which on it was the session's: one that a fork's history has too
// is shared with the fork. A waiting one has the session's log up to CoversTo, in some form, and Start is how a turn on
// it starts. With StartedCheckpoint it has no runtime session yet: a new one starts from the checkpoint, which begins
// with the text that replaced the context.
type Target struct {
	ID       events.RuntimeSessionID
	At       int64
	CoversTo events.LogPosition
	Start    events.SessionStart
}

// opening remembers the target that was used up when it was bound: a newer one, done during the turn, goes on waiting.
type opening struct {
	Target
	usesUp *Target
}

// BindingOf is for a session's history: until a fork has a runtime session of its own, it has the original's.
func BindingOf(value *Binding) core.Fact {
	return core.NewFact(value, nil,
		core.On(func(b Binding, e events.SessionCreated) Binding {
			_, b.forked = e.ForkedFrom.Session()
			return b
		}),
		core.On(func(b Binding, _ events.TurnStarted) Binding { b.turnOpen = true; return b }),
		core.OnPosition(Binding.bound),
		core.OnPosition(Binding.turnEnded),
		core.On(func(b Binding, e events.CompactionStarted) Binding { b.compactionCovers = e.CoversTo; return b }),
		core.OnPosition(func(b Binding, e events.SessionCompacted, position int64) Binding {
			if fork, ok := e.Fork.Fork(); ok {
				b.Waiting = &Target{ID: fork.RuntimeSessionID, At: position, CoversTo: b.compactionCovers, Start: events.StartedCompaction}
			}
			return b
		}),
		core.OnPosition(func(b Binding, e events.ContextReplaced, position int64) Binding {
			replacement := &Target{At: position, CoversTo: e.UpTo, Start: events.StartedCheckpoint}
			if id, ok := e.Content.RuntimeSession(); ok {
				replacement.ID, replacement.Start = id, events.StartedReplacement
			}
			if b.turnOpen {
				b.next = replacement
			} else {
				b.Waiting = replacement
			}
			return b
		}),
	)
}

// Unreceived says that the latest runtime session bound isn't known to have received a turn, so the current one stands.
func (b Binding) Unreceived() bool {
	return b.opening != nil
}

func (b Binding) bound(e events.RuntimeSessionBound, position int64) Binding {
	b.opening = &opening{Target: Target{ID: e.RuntimeSessionID, At: position}}
	if b.Waiting != nil && UsesUp(e, b.Waiting.ID) {
		b.opening.usesUp = b.Waiting
	}
	if e.Start == events.StartedNew && !b.forked {
		// Its first prompt begins with no text that could be lost.
		return b.opened()
	}
	return b
}

// turnEnded keeps what is opening after a turn that may not have been received. The next turn binds again, unless there
// is no current one to go back to and the process on the opening one still runs: then it goes on there. In a log from
// before hark bound again, it may have run on either.
func (b Binding) turnEnded(e events.TurnEnded, position int64) Binding {
	if e.Prompt != events.PromptUnconfirmed {
		b = b.opened()
		b.received = position
	}
	if b.next != nil {
		b.Waiting = b.next
	}
	b.turnOpen, b.next = false, nil
	return b
}

func (b Binding) opened() Binding {
	if b.opening == nil {
		return b
	}
	b.Current = &b.opening.Target
	if b.Waiting == b.opening.usesUp {
		b.Waiting = nil
	}
	b.opening = nil
	return b
}

// RuntimeSession is the runtime session that holds a session's conversation, up to the end of the last turn it surely
// received. The zero value is none: no turn was received yet, or a replaced context waits for the next turn.
type RuntimeSession struct {
	id   events.RuntimeSessionID
	upTo int64
}

func (b Binding) RuntimeSession() RuntimeSession {
	if b.Current == nil || b.received == 0 || b.Waiting != nil || b.next != nil {
		return RuntimeSession{}
	}
	return RuntimeSession{b.Current.ID, b.received}
}

func (r RuntimeSession) MarshalJSONTo(enc *jsontext.Encoder) error {
	if r.upTo == 0 {
		return enc.WriteToken(jsontext.String("none"))
	}
	return json.MarshalEncode(enc, struct {
		ID   events.RuntimeSessionID `json:"id"`
		UpTo int64                   `json:"upTo"`
	}{r.id, r.upTo})
}
