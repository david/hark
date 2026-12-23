package loop

import (
	"hark/core"
	"hark/events"
	"hark/sessions"
)

// binding is the runtime session that a session's turns run on, and what is to become it.
type binding struct {
	// current is the runtime session the model is known to have the conversation in, or empty.
	current string
	// waiting takes over at the next turn. It waits until a turn on it was surely received, as the text its first prompt
	// begins with may else be lost with the prompt.
	waiting *target
	// opening is the latest one bound, while no turn on it was surely received.
	opening *opening
	// compactionCovers is what the latest compaction to start covers.
	compactionCovers events.LogPosition
}

// target is a runtime session that has the session's log up to a position, in some form.
type target struct {
	id       events.RuntimeSessionID
	coversTo events.LogPosition
}

// opening remembers the target that was used up when it was bound: a newer one, done during the turn, goes on waiting.
type opening struct {
	id     events.RuntimeSessionID
	usesUp *target
}

func bindingFact(id events.SessionID, value *binding) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.On(binding.bound),
		core.On(binding.turnEnded),
		core.On(func(b binding, e events.CompactionStarted) binding { b.compactionCovers = e.CoversTo; return b }),
		core.On(func(b binding, e events.SessionCompacted) binding {
			if fork, ok := e.Fork.Fork(); ok {
				b.waiting = &target{id: fork.RuntimeSessionID, coversTo: b.compactionCovers}
			}
			return b
		}),
	)
}

func (b binding) bound(e events.RuntimeSessionBound) binding {
	b.opening = &opening{id: e.RuntimeSessionID}
	if b.waiting != nil && sessions.UsesUp(e, b.waiting.id) {
		b.opening.usesUp = b.waiting
	}
	if e.Start == events.StartedNew {
		// Its first prompt begins with no text that could be lost.
		return b.opened()
	}
	return b
}

// turnEnded keeps what is opening after a turn that may not have been received. The next turn binds again, but in a log
// from before hark did so, it ran on the same one.
func (b binding) turnEnded(e events.TurnEnded) binding {
	if e.Prompt == events.PromptUnconfirmed {
		return b
	}
	return b.opened()
}

func (b binding) opened() binding {
	if b.opening == nil {
		return b
	}
	b.current = b.opening.id.String()
	if b.waiting == b.opening.usesUp {
		b.waiting = nil
	}
	b.opening = nil
	return b
}
