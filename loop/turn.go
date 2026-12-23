package loop

import (
	"context"
	"errors"
	"fmt"

	"hark/core"
	"hark/events"
	"hark/messages/send_context_changes"
	"hark/runtimes"
	"hark/sessions"
	"hark/sessions/observe_rate_limit"
	"hark/turns/bind_runtime_session"
	"hark/turns/end_turn"
	"hark/turns/record_compaction"
	"hark/turns/report_context_window"
	"hark/turns/start_turn"
)

func (m *Manager) runTurn(w *worker) {
	turnID := w.turn
	command, err := start_turn.Parse(w.sessionID, turnID.String())
	if err != nil {
		m.cannotStart(w, err)
		return
	}
	m.sendContextChanges(w)
	var started start_turn.Started
	err = m.record(w.ctx, func(context.Context) (err error) {
		// With the turn's own context, so that a stop or a kill can't start it.
		started, err = start_turn.Handle(w.ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
		return err
	}, "recording", "turn start", "session", w.sessionID)
	switch {
	case err == nil:
	case errors.Is(err, start_turn.ErrTurnOpen), errors.Is(err, start_turn.ErrNothingPending), errors.As(err, &sessions.ErrKilled{}), errors.As(err, &sessions.ErrArchived{}), w.ctx.Err() != nil:
		return
	default:
		m.cannotStart(w, err)
		return
	}
	m.mu.Lock()
	w.turnStarted = true
	m.mu.Unlock()
	var outcome end_turn.Outcome
	if m.stoppedBy(w) == nil {
		outcome = m.drive(w, turnID, started)
	} else {
		outcome = end_turn.Outcome{StopReason: events.NoStopReason().String(), Usage: events.NoUsage()}
	}
	by := caller{core.SystemActor(), core.NoClient()}
	switch stopper := m.stoppedBy(w); {
	case stopper != nil:
		by = *stopper
		outcome.Reason, outcome.Errors = events.TurnInterrupted, nil
	case w.ctx.Err() != nil:
		outcome.Reason, outcome.Errors = events.TurnFailed, []string{serverStopped}
	}
	m.endTurn(w.sessionID, turnID, outcome, by)
}

// cannotStart holds the worker for a while: the message still waits, so the next turn is tried as soon as it is gone.
func (m *Manager) cannotStart(w *worker, err error) {
	m.cfg.Log.Error("starting a turn failed", "session", w.sessionID, "err", err)
	wait(w.ctx, longPause)
}

// sendContextChanges adds what changed in the session's loaded files to the messages that start its turn, so a change
// travels with the session's next message and never starts a turn by itself. A failure is logged and the turn goes on
// without it; the next turn sends it.
func (m *Manager) sendContextChanges(w *worker) {
	if m.cfg.Context.Read == nil {
		return
	}
	newID := func() (events.MessageID, error) { return events.NewMessageID(m.cfg.NewID()) }
	for {
		_, err := send_context_changes.Handle(w.ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), send_context_changes.Parse(w.sessionID, newID), m.cfg.Context)
		switch {
		case errors.Is(err, core.ErrConflict):
			continue
		case err == nil, errors.As(err, &sessions.ErrKilled{}), errors.As(err, &sessions.ErrArchived{}), errors.As(err, &sessions.ErrNotFound{}), w.ctx.Err() != nil:
		default:
			m.cfg.Log.Error("sending a session's changed context failed", "session", w.sessionID, "err", err)
		}
		return
	}
}

func (m *Manager) inputImages(ctx context.Context, refs events.ImageList) ([]runtimes.InputImage, error) {
	var images []runtimes.InputImage
	for _, ref := range refs.Images() {
		image, err := m.cfg.Store.Image(ctx, ref.ID.String())
		if err != nil {
			return nil, fmt.Errorf("loading image %d of a message: %w", ref.Number.Int(), err)
		}
		images = append(images, runtimes.InputImage{Number: ref.Number.Int(), MediaType: image.MediaType, Data: image.Data})
	}
	return images, nil
}

func (m *Manager) drive(w *worker, turnID events.TurnID, started start_turn.Started) end_turn.Outcome {
	defer w.finishBash()
	session, err := m.runtimeSession(w.ctx, w.sessionID, turnID, started.Number)
	if err != nil {
		return m.failed(w, err)
	}
	input := runtimes.TurnInput{TurnID: turnID.String(), TurnNumber: started.Number}
	for _, message := range started.Messages {
		images, err := m.inputImages(w.ctx, message.Images)
		if err != nil {
			return m.failed(w, err)
		}
		input.Messages = append(input.Messages, runtimes.InputMessage{
			MessageID: message.MessageID.String(),
			From:      message.From.String(),
			Text:      message.Text.String(),
			Images:    images,
		})
	}
	input.Missed = m.missedTurns(w, started.Lost, input.Messages)
	stream, err := session.Turn(w.ctx, input)
	if errors.Is(err, runtimes.ErrClosed) {
		if session, err = m.reopen(w.ctx, w.sessionID, session, turnID, started.Number); err == nil {
			stream, err = session.Turn(w.ctx, input)
		}
	}
	if err != nil {
		return m.failed(w, err)
	}
	m.turnRunning(w, session)
	text := newCoalescer(m, w, turnID)
	var sum, last runtimes.Usage
	var result *runtimes.Event
	received := false
	for stream != nil {
		var event runtimes.Event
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
		case call := <-w.calls:
			received = true
			id, err := m.requestCall(w, call.call)
			call.started <- callStarted{id, err}
			continue
		}
		switch event.Type {
		case runtimes.TextDelta, runtimes.MessageCompleted:
			received = true
		case runtimes.TurnResult:
			received = received || event.Received
		}
		switch event.Type {
		case runtimes.TextDelta:
			text.delta(event)
		case runtimes.BlockEnded:
			text.blockEnded(event.CallID)
		case runtimes.MessageCompleted:
			if u, ok := text.completed(event); ok {
				sum, last = sum.Plus(u), u
			}
		case runtimes.SessionBound:
			if err := m.bind(w, turnID, event); err != nil && !refused(err) {
				text.errs = append(text.errs, "recording the runtime session failed: "+err.Error())
			}
		case runtimes.Compacted:
			if err := m.compacted(w, turnID, event); err != nil && !refused(err) {
				text.errs = append(text.errs, "recording a compaction failed: "+err.Error())
			}
		case runtimes.ContextWindow:
			// Only a client's gauge reads it, so failing to record it doesn't fail the turn.
			if err := m.reportContextWindow(w, turnID, event); err != nil && !refused(err) {
				m.cfg.Log.Warn("recording the context window failed", "session", w.sessionID, "turn", turnID, "err", err)
			}
		case runtimes.RateLimit:
			if err := m.observeRateLimit(w, event); err != nil && !refused(err) {
				text.errs = append(text.errs, "recording a rate limit failed: "+err.Error())
			}
		case runtimes.TurnResult:
			result = &event
		}
	}
	w.finishBash()
	text.flushAll()
	errs := text.errs
	outcome := end_turn.Outcome{
		Reason:        events.TurnCompleted,
		StopReason:    events.NoStopReason().String(),
		ContextTokens: contextTokens(last),
		Received:      received,
	}
	if result == nil {
		result = &runtimes.Event{}
		errs = append(errs, "the runtime ended the turn without a result")
	} else if result.StopReason != "" {
		outcome.StopReason = result.StopReason
	}
	errs = append(errs, result.Errors...)
	outcome.RuntimeCostUSD = result.RuntimeCostUSD
	outcome.RuntimeAPIDurationMs = result.RuntimeAPIDurationMs
	if outcome.Usage, err = usage(sum); err != nil {
		errs = append(errs, err.Error())
		outcome.Usage = events.NoUsage()
	}
	if len(errs) > 0 {
		outcome.Reason = events.TurnFailed
	}
	outcome.Errors = errs
	return outcome
}

func (m *Manager) bind(w *worker, turnID events.TurnID, event runtimes.Event) error {
	command, err := bind_runtime_session.Parse(w.sessionID, turnID, event.RuntimeSessionID, event.Start)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), endTimeout)
	defer cancel()
	return bind_runtime_session.Handle(ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
}

func (m *Manager) compacted(w *worker, turnID events.TurnID, event runtimes.Event) error {
	command, err := record_compaction.Parse(w.sessionID, turnID, event.Trigger, event.PreTokens)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), endTimeout)
	defer cancel()
	return record_compaction.Handle(ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
}

func (m *Manager) reportContextWindow(w *worker, turnID events.TurnID, event runtimes.Event) error {
	command, err := report_context_window.Parse(w.sessionID, turnID, event.Model, event.ContextWindow)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), endTimeout)
	defer cancel()
	return report_context_window.Handle(ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
}

func (m *Manager) observeRateLimit(w *worker, event runtimes.Event) error {
	if event.RateLimit == nil {
		return nil
	}
	info := event.RateLimit
	command, err := observe_rate_limit.Parse(w.sessionID, info.Status, info.LimitType, info.ResetsAt, info.Utilization)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), endTimeout)
	defer cancel()
	return observe_rate_limit.Handle(ctx, m.cfg.Store, core.SystemActor(), core.NoClient(), command)
}

func (m *Manager) failed(w *worker, err error) end_turn.Outcome {
	return end_turn.Outcome{
		Reason:     events.TurnFailed,
		Errors:     []string{err.Error()},
		StopReason: events.NoStopReason().String(),
		Usage:      events.NoUsage(),
	}
}

// endTurn records the turn's end, or a simpler one when it can't be recorded as it is: without an end the session would
// never start another turn.
func (m *Manager) endTurn(id events.SessionID, turnID events.TurnID, outcome end_turn.Outcome, by caller) {
	now := m.cfg.Now()
	end := func(outcome end_turn.Outcome) error {
		command, err := end_turn.Parse(id, turnID, outcome, now)
		if err != nil {
			return err
		}
		return m.record(m.ctx, func(ctx context.Context) error {
			return end_turn.Handle(ctx, m.cfg.Store, by.actor, by.client, command)
		}, "recording", "turn end", "session", id, "turn", turnID)
	}
	err := end(outcome)
	if err != nil && !errors.As(err, &core.StorageError{}) {
		m.cfg.Log.Error("a turn's end can't be recorded as it is", "session", id, "turn", turnID, "err", err)
		err = end(end_turn.Outcome{
			Reason:     events.TurnFailed,
			Errors:     []string{unsaved("the turn's end could not be recorded as it was", err, outcome.Errors...)},
			StopReason: events.NoStopReason().String(),
			Usage:      events.NoUsage(),
			Received:   outcome.Received,
		})
	}
	if err != nil {
		m.cfg.Log.Error("ending a turn failed", "session", id, "turn", turnID, "err", err)
	}
}

func usage(u runtimes.Usage) (events.Usage, error) {
	return events.NewUsage(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens)
}

func contextTokens(u runtimes.Usage) int64 {
	return u.InputTokens + u.CacheReadTokens + u.CacheCreationTokens
}
