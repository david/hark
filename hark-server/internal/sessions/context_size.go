package sessions

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

// ContextSize is how full a session's context is, projected from its events. Its zero value knows nothing.
type ContextSize struct {
	window, used int64
	// base is the size the next turn's growth is counted from, or 0 when that turn's size can't be compared with it.
	base  int64
	added *int64
	// replaced is set until a turn tells the size after the context was replaced.
	replaced bool
	// outdated is set when the context is replaced while a turn is running, which goes on with the old one.
	running, outdated bool
}

// ContextSizeOf is the size as a session's events tell it; the tags are those of the session, or none for a History.
func ContextSizeOf(tags []core.Tag, value *ContextSize) core.Fact {
	return core.NewFact(value, tags,
		core.On(ContextSize.WindowReported),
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

func (c ContextSize) Replaced(events.ContextReplaced) ContextSize {
	c.used, c.base, c.added, c.replaced, c.outdated = 0, 0, nil, true, c.running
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
	return c
}

func (c ContextSize) TurnEnded(e events.TurnEnded) ContextSize {
	c.running = false
	tokens := e.ContextTokens.Int()
	// A turn with no completed request has 0 tokens: the context is as it was.
	if tokens == 0 || c.outdated {
		return c
	}
	c.added = nil
	if c.base > 0 {
		added := tokens - c.base
		c.added = &added
	}
	c.used, c.base, c.replaced = tokens, tokens, false
	return c
}

func (c ContextSize) MarshalJSONTo(enc *jsontext.Encoder) error {
	view := struct {
		Used   any `json:"used"`
		Window any `json:"window"`
		Left   any `json:"left"`
		Added  any `json:"added"`
	}{"none", "none", "none", "none"}
	if c.replaced {
		view.Used = "replaced"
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
