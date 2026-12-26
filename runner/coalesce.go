package runner

import (
	"slices"
	"strings"
	"time"

	"hark/runner/protocol"
	"hark/runtimes"
)

// maxPiece caps one appended event, so a buffer never grows without bound.
const maxPiece = 64 << 10

type coalescer struct {
	turn     *turn
	interval time.Duration
	messages map[string]string
	buffers  []*buffer
	timer    *time.Timer
	errs     []string
	// sum and last are the usage of the messages that were recorded as completed.
	sum, last protocol.Usage
}

type buffer struct {
	call, kind string
	text       strings.Builder
	deadline   time.Time
}

func newCoalescer(turn *turn, interval time.Duration) *coalescer {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	return &coalescer{turn: turn, interval: interval, messages: map[string]string{}, timer: timer}
}

func (c *coalescer) message(call string) string {
	id := c.messages[call]
	if id == "" {
		id = c.turn.newID()
		c.messages[call] = id
	}
	return id
}

func (c *coalescer) delta(event runtimes.Event) {
	if event.Text == "" {
		return
	}
	c.message(event.CallID)
	i := slices.IndexFunc(c.buffers, func(b *buffer) bool { return b.call == event.CallID && b.kind == event.Kind })
	if i < 0 {
		c.buffers = append(c.buffers, &buffer{call: event.CallID, kind: event.Kind})
		i = len(c.buffers) - 1
	}
	b := c.buffers[i]
	if b.text.Len() == 0 {
		b.deadline = time.Now().Add(c.interval)
	}
	b.text.WriteString(event.Text)
	if c.interval <= 0 || b.text.Len() >= maxPiece {
		c.flush(b)
	}
	c.arm()
}

func (c *coalescer) blockEnded(call string) {
	c.flushCall(call)
	c.arm()
}

func (c *coalescer) completed(event runtimes.Event) {
	c.flushCall(event.CallID)
	c.arm()
	failed := c.unless("recording a reply failed")
	c.turn.later(protocol.Record{Type: protocol.RecordMessageCompleted, MessageID: c.message(event.CallID), Event: told(event)}, func(err error) {
		if err == nil {
			c.sum, c.last = c.sum.Plus(event.Usage), event.Usage
		}
		failed(err)
	})
}

// unless adds what went wrong with a record to the turn's errors.
func (c *coalescer) unless(what string) func(error) {
	return func(err error) {
		if err != nil && !refused(err) {
			c.errs = append(c.errs, what+": "+err.Error())
		}
	}
}

func (c *coalescer) due() {
	now := time.Now()
	for _, b := range c.buffers {
		if b.text.Len() > 0 && !now.Before(b.deadline) {
			c.flush(b)
		}
	}
	c.arm()
}

func (c *coalescer) flushAll() {
	for _, b := range c.buffers {
		c.flush(b)
	}
	c.timer.Stop()
}

func (c *coalescer) flushCall(call string) {
	for _, b := range c.buffers {
		if b.call == call {
			c.flush(b)
		}
	}
}

func (c *coalescer) flush(b *buffer) {
	if b.text.Len() == 0 {
		return
	}
	text := b.text.String()
	b.text.Reset()
	c.turn.later(protocol.Record{Type: protocol.RecordText, MessageID: c.message(b.call), Text: text, Thinking: b.kind == runtimes.KindThinking}, c.unless("recording a reply failed"))
}

func (c *coalescer) arm() {
	var next time.Time
	for _, b := range c.buffers {
		if b.text.Len() > 0 && (next.IsZero() || b.deadline.Before(next)) {
			next = b.deadline
		}
	}
	if next.IsZero() {
		c.timer.Stop()
		return
	}
	c.timer.Reset(time.Until(next))
}
