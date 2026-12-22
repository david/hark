package loop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"hark/core"
	"hark/events"
	"hark/runtimes"
	"hark/sessions"
	"hark/turns/append_assistant_text"
	"hark/turns/bind_runtime_session"
	"hark/turns/complete_assistant_message"
	"hark/turns/record_compaction"
	"hark/turns/report_context_window"
)

// maxPiece caps one appended event, so a buffer never grows without bound.
const maxPiece = 64 << 10

type coalescer struct {
	m        *Manager
	w        *worker
	turn     events.TurnID
	interval time.Duration
	messages map[string]events.MessageID
	buffers  []*buffer
	timer    *time.Timer
	errs     []string
}

type buffer struct {
	call, kind string
	text       strings.Builder
	deadline   time.Time
}

func newCoalescer(m *Manager, w *worker, turn events.TurnID) *coalescer {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	return &coalescer{m: m, w: w, turn: turn, interval: m.cfg.TextFlush, messages: map[string]events.MessageID{}, timer: timer}
}

func (c *coalescer) message(call string) (events.MessageID, error) {
	if id, ok := c.messages[call]; ok {
		return id, nil
	}
	id, err := events.NewMessageID(c.m.cfg.NewID())
	if err != nil {
		return id, err
	}
	c.messages[call] = id
	return id, nil
}

func (c *coalescer) delta(event runtimes.Event) {
	if event.Text == "" {
		return
	}
	if _, err := c.message(event.CallID); err != nil {
		c.errs = append(c.errs, err.Error())
		return
	}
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

func (c *coalescer) completed(event runtimes.Event) (runtimes.Usage, bool) {
	c.flushCall(event.CallID)
	c.arm()
	id, err := c.message(event.CallID)
	if err == nil {
		err = c.complete(id, event)
	}
	if err != nil && !refused(err) {
		c.errs = append(c.errs, "recording a reply failed: "+err.Error())
		return runtimes.Usage{}, false
	}
	return event.Usage, err == nil
}

func (c *coalescer) complete(id events.MessageID, event runtimes.Event) error {
	u, err := usage(event.Usage)
	if err != nil {
		return err
	}
	command, err := complete_assistant_message.Parse(c.w.sessionID, c.turn, id, event.RuntimeMessageID, event.Model, u, event.StopReason)
	if err != nil {
		return err
	}
	ctx, cancel := c.recordContext()
	defer cancel()
	return complete_assistant_message.Handle(ctx, c.m.cfg.Store, core.SystemActor(), core.NoClient(), command)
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
	if err := c.appendText(c.messages[b.call], text, b.kind == runtimes.KindThinking); err != nil && !refused(err) {
		c.errs = append(c.errs, "recording a reply failed: "+err.Error())
	}
}

func (c *coalescer) appendText(id events.MessageID, text string, thinking bool) error {
	command, err := append_assistant_text.Parse(c.w.sessionID, c.turn, id, text, thinking)
	if err != nil {
		return err
	}
	ctx, cancel := c.recordContext()
	defer cancel()
	return append_assistant_text.Handle(ctx, c.m.cfg.Store, core.SystemActor(), core.NoClient(), command)
}

// recordContext outlives the turn's own context, so a server stop still records what streamed before it.
func (c *coalescer) recordContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(c.w.ctx), endTimeout)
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

// refused is a refusal because the turn closed or the session was killed: the event is dropped, as nothing new may be recorded.
func refused(err error) bool {
	return errors.Is(err, append_assistant_text.ErrTurnNotOpen) ||
		errors.Is(err, complete_assistant_message.ErrTurnNotOpen) ||
		errors.Is(err, bind_runtime_session.ErrTurnNotOpen) ||
		errors.Is(err, record_compaction.ErrTurnNotOpen) ||
		errors.Is(err, report_context_window.ErrTurnNotOpen) ||
		errors.As(err, &sessions.ErrKilled{})
}
