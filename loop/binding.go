package loop

import (
	"hark/core"
	"hark/events"
	"hark/sessions"
)

// binding is the runtime session that a session's turns run on, and what is to become it.
type binding struct {
	// current is the runtime session the model is known to have the conversation in, if any.
	current *target
	// waiting takes over at the next turn. It waits until a turn on it was surely received, as the text its first prompt
	// begins with may else be lost with the prompt.
	waiting *target
	// opening is the latest one bound, while no turn on it was surely received.
	opening *opening
	// compactionCovers is what the latest compaction to start covers.
	compactionCovers events.LogPosition
	// forked is set for a fork, whose first prompt always begins with a note.
	forked bool
	// next is a context replaced while a turn runs: that turn neither starts on it nor uses it up.
	turnOpen bool
	next     *target
}

// target is a runtime session, and the position from which on it was the session's: one that a fork's history has too
// is shared with the fork. A waiting one has the session's log up to coversTo, in some form. One that is a replacement
// has no runtime session yet: a new one starts from the checkpoint, which begins with the replacement's text.
type target struct {
	id          events.RuntimeSessionID
	at          int64
	coversTo    events.LogPosition
	replacement bool
}

// opening remembers the target that was used up when it was bound: a newer one, done during the turn, goes on waiting.
type opening struct {
	target
	usesUp *target
}

// bindingFact is for a session's history: until a fork has a runtime session of its own, it has the original's.
func bindingFact(value *binding) core.Fact {
	return core.NewFact(value, nil,
		core.On(func(b binding, e events.SessionCreated) binding {
			_, b.forked = e.ForkedFrom.Session()
			return b
		}),
		core.On(func(b binding, _ events.TurnStarted) binding { b.turnOpen = true; return b }),
		core.OnPosition(binding.bound),
		core.On(binding.turnEnded),
		core.On(func(b binding, e events.CompactionStarted) binding { b.compactionCovers = e.CoversTo; return b }),
		core.OnPosition(func(b binding, e events.SessionCompacted, position int64) binding {
			if fork, ok := e.Fork.Fork(); ok {
				b.waiting = &target{id: fork.RuntimeSessionID, at: position, coversTo: b.compactionCovers}
			}
			return b
		}),
		core.OnPosition(func(b binding, e events.ContextReplaced, position int64) binding {
			replacement := &target{at: position, coversTo: e.UpTo, replacement: true}
			if b.turnOpen {
				b.next = replacement
			} else {
				b.waiting = replacement
			}
			return b
		}),
	)
}

func (b binding) bound(e events.RuntimeSessionBound, position int64) binding {
	b.opening = &opening{target: target{id: e.RuntimeSessionID, at: position}}
	if b.waiting != nil && sessions.UsesUp(e, b.waiting.id) {
		b.opening.usesUp = b.waiting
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
func (b binding) turnEnded(e events.TurnEnded) binding {
	if e.Prompt != events.PromptUnconfirmed {
		b = b.opened()
	}
	if b.next != nil {
		b.waiting = b.next
	}
	b.turnOpen, b.next = false, nil
	return b
}

func (b binding) opened() binding {
	if b.opening == nil {
		return b
	}
	b.current = &b.opening.target
	if b.waiting == b.opening.usesUp {
		b.waiting = nil
	}
	b.opening = nil
	return b
}
