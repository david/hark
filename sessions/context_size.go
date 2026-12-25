package sessions

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"

	"hark/core"
	"hark/events"
)

// ContextSize is how full a session's context is, projected from its events. Its zero value knows nothing.
type ContextSize struct {
	window, used int64
	// base is the size the next turn's growth is counted from, or 0 when that turn's size can't be compared with it.
	base  int64
	added *int64
	// shrunk is "compacted" or "replaced" until a turn tells the size after that.
	shrunk string
	// fork is a compacted fork no turn runs on yet. A turn that ends while there is one ran beside the compaction, in
	// the old runtime session, so its size is the old context's.
	fork *events.RuntimeSessionID
	// outdated is set when the context is replaced while a turn is running, which goes on with the old one.
	running, outdated bool
}

// ContextSizeOf is the size as a session's events tell it; the tags are those of the session, or none for a History.
func ContextSizeOf(tags []core.Tag, value *ContextSize) core.Fact {
	return core.NewFact(value, tags,
		core.On(ContextSize.WindowReported),
		core.On(ContextSize.Compacted),
		core.On(ContextSize.Replaced),
		core.On(ContextSize.TurnStarted),
		core.On(ContextSize.Bound),
		core.On(ContextSize.TurnEnded),
	)
}

func (c ContextSize) WindowReported(e events.ContextWindowReported) ContextSize {
	c.window = e.ContextWindow.Int()
	return c
}

func (c ContextSize) Compacted(e events.SessionCompacted) ContextSize {
	c.base = 0
	if fork, ok := e.Fork.Fork(); ok {
		c.used, c.added, c.shrunk, c.fork = 0, nil, "compacted", &fork.RuntimeSessionID
	}
	return c
}

func (c ContextSize) Replaced(events.ContextReplaced) ContextSize {
	c.used, c.base, c.added, c.shrunk, c.fork, c.outdated = 0, 0, nil, "replaced", nil, c.running
	return c
}

func (c ContextSize) TurnStarted(events.TurnStarted) ContextSize {
	c.running, c.outdated = true, false
	return c
}

func (c ContextSize) Bound(e events.RuntimeSessionBound) ContextSize {
	if e.Start == events.StartedNew || e.Start == events.StartedCheckpoint {
		c.base = 0
	}
	if c.fork != nil && UsesUp(e, *c.fork) {
		c.fork = nil
	}
	return c
}

// UsesUp says whether a binding ends the wait of a compacted copy that was to take over: a turn bound that copy, or a
// copy of it, or a runtime session that started afresh, so that the compacted copy is lost. A turn may still bind an
// older one, or a copy of what the session was on, after a newer one is done, which then goes on waiting.
func UsesUp(e events.RuntimeSessionBound, waiting events.RuntimeSessionID) bool {
	switch e.Start {
	case events.StartedCopy:
		return false
	case events.StartedCompaction, events.StartedReplacement:
		if source, copied := e.CopyOf.RuntimeSession(); copied {
			return source == waiting
		}
		return e.RuntimeSessionID == waiting
	}
	return true
}

func (c ContextSize) TurnEnded(e events.TurnEnded) ContextSize {
	c.running = false
	tokens := e.ContextTokens.Int()
	// A turn with no completed request has 0 tokens: the context is as it was.
	if tokens == 0 || c.fork != nil || c.outdated {
		return c
	}
	c.added = nil
	if c.base > 0 {
		added := tokens - c.base
		c.added = &added
	}
	c.used, c.base, c.shrunk = tokens, tokens, ""
	return c
}

func (c ContextSize) MarshalJSONTo(enc *jsontext.Encoder) error {
	view := struct {
		Used   any `json:"used"`
		Window any `json:"window"`
		Left   any `json:"left"`
		Added  any `json:"added"`
	}{"none", "none", "none", "none"}
	if c.shrunk != "" {
		view.Used = c.shrunk
	}
	if c.used > 0 {
		view.Used = c.used
	}
	if c.window > 0 {
		view.Window = c.window
	}
	if c.used > 0 && c.window > 0 {
		// Rounded as hark tui's gauge is.
		view.Left = 100 - min(100, int64(math.Round(float64(c.used)*100/float64(c.window))))
	}
	if c.added != nil {
		view.Added = *c.added
	}
	return json.MarshalEncode(enc, view)
}
