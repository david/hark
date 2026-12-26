package loop

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"hark/core"
	"hark/events"
	"hark/messages/send_context_changes"
	"hark/runner"
	"hark/runtimes"
	"hark/sessions"
	"hark/turns/end_turn"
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
	window := m.takeWindow(started.Messages)
	m.mu.Lock()
	w.turnStarted = true
	m.mu.Unlock()
	var outcome end_turn.Outcome
	if m.stoppedBy(w) == nil {
		outcome = m.drive(w, started, window)
	} else {
		outcome = end_turn.Outcome{StopReason: events.NoStopReason().String(), Usage: events.NoUsage()}
	}
	by := caller{core.SystemActor(), core.NoClient()}
	switch stopper := m.ending(w); {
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

// drive has the session's runner run the turn. A second runner takes over from one whose runtime takes no more turns, such
// as one whose process stopped.
func (m *Manager) drive(w *worker, started start_turn.Started, window core.WindowID) end_turn.Outcome {
	var turn *runner.Turn
	for range 2 {
		r, err := m.sessionRunner(w.ctx, w.sessionID, w.turn, started.Number)
		if err == nil && turn == nil {
			turn, err = m.turnOrder(w, started, window)
		}
		if err != nil {
			return failed(err.Error())
		}
		m.give(w, r, turn)
		said, err := m.listen(w, r)
		if err != nil {
			outcome := failed(err.Error())
			outcome.Received = m.answered(w.sessionID, w.turn)
			return outcome
		}
		if !said.closed {
			return outcomeOf(said.outcome)
		}
		m.replace(r)
	}
	return failed(runtimes.ErrClosed.Error())
}

func (m *Manager) turnOrder(w *worker, started start_turn.Started, window core.WindowID) (*runner.Turn, error) {
	turn := &runner.Turn{Input: runtimes.TurnInput{TurnID: w.turn.String(), TurnNumber: started.Number}}
	if !window.IsNone() {
		turn.Window = window.String()
	}
	for _, message := range started.Messages {
		images, err := m.inputImages(w.ctx, message.Images)
		if err != nil {
			return nil, err
		}
		turn.Input.Messages = append(turn.Input.Messages, runtimes.InputMessage{
			MessageID: message.MessageID.String(),
			From:      message.From.String(),
			Text:      message.Text.String(),
			Images:    images,
		})
	}
	turn.Input.Missed = m.missedTurns(w, started.Lost, turn.Input.Messages)
	return turn, nil
}

// listen waits for the runner's word on the turn. Once the worker is to stop, the runner is told to, and killed if it
// doesn't.
func (m *Manager) listen(w *worker, r *liveRunner) (said, error) {
	stopped := w.ctx.Done()
	for {
		select {
		case s := <-w.said:
			return s, nil
		case <-r.exited:
			select {
			case s := <-w.said:
				return s, nil
			default:
			}
			return said{}, fmt.Errorf("the process that ran the turn died: %w", cmp.Or(r.err, errors.New("it exited")))
		case <-stopped:
			stopped = nil
			m.end(r)
		}
	}
}

func outcomeOf(o runner.Outcome) end_turn.Outcome {
	outcome := end_turn.Outcome{
		Reason:               events.TurnCompleted,
		Errors:               o.Errors,
		StopReason:           o.StopReason,
		ContextTokens:        o.ContextTokens,
		RuntimeCostUSD:       o.RuntimeCostUSD,
		TurnCostUSD:          o.TurnCostUSD,
		RuntimeAPIDurationMs: o.RuntimeAPIDurationMs,
		Received:             o.Received,
	}
	var err error
	if outcome.Usage, err = usage(o.Usage); err != nil {
		outcome.Errors = append(outcome.Errors, err.Error())
		outcome.Usage = events.NoUsage()
	}
	if len(outcome.Errors) > 0 {
		outcome.Reason = events.TurnFailed
	}
	return outcome
}

func failed(why string) end_turn.Outcome {
	return end_turn.Outcome{
		Reason:     events.TurnFailed,
		Errors:     []string{why},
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
