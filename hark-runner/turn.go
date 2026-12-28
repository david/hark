package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"
	"uuid"

	"github.com/david/hark/hark-runner/protocol"
)

// turn is one that the server ordered. Its fields in the second group are guarded by mu.
type turn struct {
	r           *runner
	id          string
	order       protocol.Turn
	ctx         context.Context
	tools       context.Context
	cancelTools context.CancelFunc
	// interruptible ends with the turn's work in the runtime.
	interruptible context.Context
	endInterrupts context.CancelFunc
	calls         chan callRequest
	idle          chan struct{}
	ids           int
	received      bool
	unanswered    []unanswered

	mu          sync.Mutex
	interrupted bool
	running     Session
	bashClosed  bool

	interrupts sync.WaitGroup
	bashCalls  sync.WaitGroup
	idleOnce   sync.Once
}

func newTurn(ctx context.Context, r *runner, order protocol.Turn) *turn {
	tools, cancelTools := context.WithCancel(ctx)
	interruptible, endInterrupts := context.WithCancel(ctx)
	return &turn{
		r:             r,
		id:            order.Input.TurnID,
		order:         order,
		ctx:           ctx,
		tools:         tools,
		cancelTools:   cancelTools,
		interruptible: interruptible,
		endInterrupts: endInterrupts,
		calls:         make(chan callRequest),
		idle:          make(chan struct{}),
	}
}

// newID derives the IDs of a turn's messages and commands from the turn's own and a count. Only the goroutine that
// drives the turn may call it.
func (t *turn) newID() string {
	t.ids++
	return hashedID(fmt.Sprintf("hark turn %s %d", t.id, t.ids))
}

// hashedID always gives the same ID for a seed: a turn's IDs never change, so what is sent again names the same things.
func hashedID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	var id uuid.UUID
	copy(id[:], sum[:16])
	id[6] = id[6]&0x0f | 0x80
	id[8] = id[8]&0x3f | 0x80
	return id.String()
}

func (t *turn) record(record protocol.Record) error {
	record.TurnID = t.id
	return t.r.record(record)
}

// unanswered is a record whose answer the turn needn't wait for, and what to do once it is there.
type unanswered struct {
	answer <-chan error
	then   func(error)
}

func (t *turn) later(record protocol.Record, then func(error)) {
	record.TurnID = t.id
	t.unanswered = append(t.unanswered, unanswered{t.r.post(record), then})
	for len(t.unanswered) > 0 {
		select {
		case err := <-t.unanswered[0].answer:
			t.answered(err)
		default:
			return
		}
	}
}

func (t *turn) answered(err error) {
	t.unanswered[0].then(err)
	t.unanswered = t.unanswered[1:]
}

func (t *turn) awaitAnswers() {
	for len(t.unanswered) > 0 {
		t.answered(<-t.unanswered[0].answer)
	}
}

func (t *turn) interrupt() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.interrupted = true
	t.cancelTools()
	if t.running != nil {
		t.interruptRuntime(t.running)
	}
}

// interruptRuntime needs mu held.
func (t *turn) interruptRuntime(session Session) {
	t.interrupts.Go(func() {
		ctx, cancel := context.WithTimeout(t.interruptible, interruptTimeout)
		defer cancel()
		if err := session.Interrupt(ctx); err != nil && t.interruptible.Err() == nil {
			t.r.log.Error("interrupting a runtime session failed", "session", t.r.start.Session.SessionID, "err", err)
		}
	})
}

// finishInterrupts makes sure that no interrupt of this turn still reaches the runtime, which would stop the next one.
func (t *turn) finishInterrupts() {
	t.mu.Lock()
	t.running = nil
	t.mu.Unlock()
	t.endInterrupts()
	t.interrupts.Wait()
}

func (t *turn) nowRunning(session Session) {
	t.mu.Lock()
	t.running = session
	interrupted := t.interrupted
	if interrupted {
		t.interruptRuntime(session)
	}
	t.mu.Unlock()
	if interrupted {
		t.interrupts.Wait()
	}
}

func (r *runner) runTurn(t *turn) {
	defer t.cancelTools()
	outcome, err := r.drive(t)
	t.finishInterrupts()
	if errors.Is(err, ErrClosed) {
		r.leave(t.record(protocol.Record{Type: protocol.RecordClosed}))
		return
	}
	if err != nil {
		outcome = protocol.Outcome{Errors: []string{err.Error()}, StopReason: "none"}
	}
	if err := t.record(protocol.Record{Type: protocol.RecordTurnEnded, Outcome: &outcome}); err != nil {
		// A turn whose end isn't recorded goes on forever, but the server ends that of a runner that failed.
		r.leave(fmt.Errorf("a turn's end was not recorded: %w", err))
	}
}

// drive fails when the turn didn't reach the runtime.
func (r *runner) drive(t *turn) (protocol.Outcome, error) {
	defer t.finishBash()
	if err := r.open(t.ctx); err != nil {
		return protocol.Outcome{}, err
	}
	if r.session == nil {
		return protocol.Outcome{}, ErrClosed
	}
	stream, err := r.session.Turn(t.ctx, t.order.Input)
	if err != nil {
		return protocol.Outcome{}, err
	}
	t.nowRunning(r.session)
	text := newCoalescer(t, time.Duration(r.start.TextFlushMs)*time.Millisecond)
	var result *Event
	for stream != nil {
		var event Event
		var open bool
		select {
		case event, open = <-stream:
			if !open {
				stream = nil
				continue
			}
		case <-text.timer.C:
			text.due()
			continue
		case call := <-t.calls:
			t.received = true
			id := t.newID()
			answer := r.post(protocol.Record{Type: protocol.RecordToolRequested, TurnID: t.id, ToolCallID: id, Call: &call.call})
			go func() { call.started <- callStarted{id, <-answer} }()
			continue
		}
		switch event.Type {
		case TextDelta:
			t.received = true
			text.delta(event)
		case BlockEnded:
			text.blockEnded(event.CallID)
		case MessageCompleted:
			t.received = true
			text.completed(event)
		case SessionBound:
			t.later(protocol.Record{Type: protocol.RecordBound, Event: told(event)}, text.unless("recording the runtime session failed"))
		case ContextWindow:
			// Only a client's gauge reads it, so failing to record it doesn't fail the turn.
			t.later(protocol.Record{Type: protocol.RecordContextWindow, Event: told(event)}, func(error) {})
		case RateLimit:
			// Only a client's status bar reads them, so losing some doesn't fail the turn.
			if r.connected() {
				r.server.Record(t.ctx, protocol.Record{Type: protocol.RecordRateLimits, TurnID: t.id, Event: told(event)})
			}
		case TurnResult:
			t.received = t.received || event.Received
			result = &event
		}
	}
	t.finishBash()
	text.flushAll()
	t.awaitAnswers()
	last := text.last
	outcome := protocol.Outcome{Errors: text.errs, StopReason: "none", Usage: text.sum, ContextTokens: last.InputTokens + last.CacheReadTokens + last.CacheCreationTokens, Received: t.received}
	if result == nil {
		outcome.Errors = append(outcome.Errors, "the runtime ended the turn without a result")
		return outcome, nil
	}
	if result.StopReason != "" {
		outcome.StopReason = result.StopReason
	}
	outcome.Errors = append(outcome.Errors, result.Errors...)
	outcome.RuntimeCostUSD = result.RuntimeCostUSD
	outcome.TurnCostUSD = result.TurnCostUSD
	outcome.RuntimeAPIDurationMs = result.RuntimeAPIDurationMs
	return outcome, nil
}

// told is what the server gets of an event that it records.
func told(e Event) *protocol.Event {
	return &protocol.Event{
		Type:             e.Type,
		CallID:           e.CallID,
		RuntimeMessageID: e.RuntimeMessageID,
		Model:            e.Model,
		StopReason:       e.StopReason,
		RuntimeSessionID: e.RuntimeSessionID,
		Start:            e.Start,
		CopyOf:           e.CopyOf,
		RateLimits:       e.RateLimits,
		ContextWindow:    e.ContextWindow,
		Usage:            e.Usage,
		Received:         e.Received,
	}
}

func refused(err error) bool {
	return errors.As(err, &protocol.Refused{})
}
