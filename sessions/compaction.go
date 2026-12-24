package sessions

import (
	"fmt"

	"hark/core"
	"hark/events"
)

type ErrNothingToCompact struct {
	SessionID events.SessionID
	Compacted bool
	// Replaced is set while the context was replaced and no turn has run on the new one.
	Replaced bool
}

func (e ErrNothingToCompact) Error() string {
	if e.Replaced {
		return fmt.Sprintf("session %s has nothing new to compact: its context was replaced, and the model has answered no turn since", e.SessionID)
	}
	if e.Compacted {
		return fmt.Sprintf("session %s has nothing new to compact: the model has answered no turn since its last compaction", e.SessionID)
	}
	return fmt.Sprintf("session %s has nothing to compact: the model has answered none of its turns yet", e.SessionID)
}

// Compaction is where a session's compaction stands, and what the next one would cover: the session up to the end of
// the last turn that its runtime certainly received. A turn counts once the model answered in it or it completed; one
// interrupted while the runtime was starting never reached it, so covering it would lose its messages.
type Compaction struct {
	requested, started, turnOpen, answered bool
	received, covered, covering            int64
	// replaced is set until a turn that started after the context was replaced is received: until then the runtime
	// session only has the old context. fresh says that the latest turn is such a one.
	replaced, fresh bool
}

func CompactionOf(id events.SessionID, value *Compaction) core.Fact {
	return core.NewFact(value, []core.Tag{id.Tag()},
		core.On(func(c Compaction, _ events.TurnStarted) Compaction {
			c.turnOpen, c.answered, c.fresh = true, false, true
			return c
		}),
		core.On(func(c Compaction, _ events.AssistantTextAppended) Compaction { c.answered = true; return c }),
		core.On(func(c Compaction, _ events.AssistantMessageCompleted) Compaction { c.answered = true; return c }),
		core.On(func(c Compaction, _ events.ToolCallRequested) Compaction { c.answered = true; return c }),
		core.OnPosition(func(c Compaction, e events.TurnEnded, position int64) Compaction {
			c.turnOpen = false
			if c.answered || e.Reason == events.TurnCompleted {
				c.received = position
				c.replaced = c.replaced && !c.fresh
			}
			return c
		}),
		core.On(func(c Compaction, _ events.CompactionRequested) Compaction { c.requested = true; return c }),
		core.On(func(c Compaction, e events.CompactionStarted) Compaction {
			c.started, c.covering = true, e.CoversTo.Int()
			return c
		}),
		core.On(func(c Compaction, _ events.CompactionFailed) Compaction {
			c.requested, c.started = false, false
			return c
		}),
		core.On(func(c Compaction, e events.SessionCompacted) Compaction {
			if _, ok := e.Fork.Fork(); ok {
				c.requested, c.started, c.covered = false, false, c.covering
			}
			return c
		}),
		core.On(func(c Compaction, _ events.ContextReplaced) Compaction { c.replaced, c.fresh = true, false; return c }),
	)
}

// Open says whether a compaction was requested and hasn't ended.
func (c Compaction) Open() bool {
	return c.requested
}

// Waiting says whether a compaction was requested and hasn't started.
func (c Compaction) Waiting() bool {
	return c.requested && !c.started
}

func (c Compaction) TurnOpen() bool {
	return c.turnOpen
}

// CoversTo is the position a compaction started now would cover the session up to, or ErrNothingToCompact.
func (c Compaction) CoversTo(id events.SessionID) (events.LogPosition, error) {
	if c.replaced {
		return events.LogPosition{}, ErrNothingToCompact{SessionID: id, Replaced: true}
	}
	if c.received == c.covered {
		return events.LogPosition{}, ErrNothingToCompact{SessionID: id, Compacted: c.covered > 0}
	}
	return events.NewLogPosition(c.received)
}
