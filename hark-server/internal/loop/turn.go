package loop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/messages/send_context_changes"
	"github.com/david/hark/hark-server/internal/sessions"
	"github.com/david/hark/hark-server/internal/turns/end_turn"
	"github.com/david/hark/hark-server/internal/turns/start_turn"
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
	store := m.cfg.Store.With(func(ctx context.Context, q *core.Queries) error {
		return q.InsertOpenTurn(ctx, turnID.String())
	})
	err = m.record(w.ctx, func(context.Context) (err error) {
		// With the turn's own context, so that a stop or a kill can't start it.
		started, err = start_turn.Handle(w.ctx, store, core.SystemActor(), core.NoClient(), command)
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
	w.started = &started
	m.mu.Lock()
	w.turnStarted = true
	m.mu.Unlock()
	m.finishTurn(w, window)
}

// finishTurn has a turn that started run, and records its end, unless it is left to the next server.
func (m *Manager) finishTurn(w *worker, window core.WindowID) {
	said := said{outcome: protocol.Outcome{StopReason: events.NoStopReason().String()}}
	if m.stoppedBy(w) == nil || w.runner != nil {
		var err error
		if said, err = m.drive(w, window); err != nil {
			if m.isLeaving() {
				w.unsaved = errAgain
				return
			}
			said.outcome = protocol.Outcome{Errors: []string{err.Error()}, StopReason: events.NoStopReason().String(), Received: errors.As(err, &diedError{}) && m.answered(w.sessionID, w.turn)}
		}
	}
	outcome := outcomeOf(said.outcome)
	by := caller{core.SystemActor(), core.NoClient()}
	switch stopper := m.ending(w); {
	case stopper != nil:
		by = *stopper
		outcome.Reason, outcome.Errors = events.TurnInterrupted, nil
	case w.ctx.Err() != nil && !m.isLeaving():
		outcome.Reason, outcome.Errors = events.TurnFailed, []string{serverStopped}
	}
	w.unsaved = m.endTurn(w.sessionID, w.turn, outcome, by, func(ctx context.Context, q *core.Queries) error {
		if said.seq == 0 {
			return nil
		}
		return q.SetRunnerSeq(ctx, core.SetRunnerSeqParams{ID: w.runner.id, LastSeq: said.seq})
	})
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

func (m *Manager) inputImages(ctx context.Context, refs events.ImageList) ([]protocol.InputImage, error) {
	var images []protocol.InputImage
	for _, ref := range refs.Images() {
		image, err := m.cfg.Store.Image(ctx, ref.ID.String())
		if err != nil {
			return nil, fmt.Errorf("loading image %d of a message: %w", ref.Number.Int(), err)
		}
		images = append(images, protocol.InputImage{Number: ref.Number.Int(), MediaType: image.MediaType, Data: image.Data})
	}
	return images, nil
}

// drive has a runner run the turn: the one that has it, or else the session's. Another takes over from one whose runtime
// takes no more turns, such as one whose process stopped. It fails when the turn didn't run to its end.
func (m *Manager) drive(w *worker, window core.WindowID) (said, error) {
	if w.runner != nil {
		said, err := m.listen(w, w.runner)
		if err != nil || !said.closed {
			return said, err
		}
	}
	var order *protocol.Turn
	for range 2 {
		started, err := m.startedOf(w)
		if err != nil {
			return said{}, err
		}
		r, err := m.sessionRunner(w.ctx, w.sessionID, w.turn, started.Number)
		if err == nil && order == nil {
			order, err = m.turnOrder(w, started, window)
		}
		if err == nil {
			err = m.give(w, r, order)
		}
		if err != nil {
			return said{}, err
		}
		said, err := m.listen(w, r)
		if err != nil || !said.closed {
			return said, err
		}
		m.replace(r)
	}
	return said{}, errClosed
}

// errClosed is for a turn that no runner takes.
var errClosed = errors.New("the runtime session is closed")

// startedOf reads from the log what the last server knew when it started the turn.
func (m *Manager) startedOf(w *worker) (start_turn.Started, error) {
	if w.started != nil {
		return *w.started, nil
	}
	var started start_turn.Started
	err := m.record(w.ctx, func(ctx context.Context) (err error) {
		started, err = start_turn.Open(ctx, m.cfg.Store, w.sessionID)
		return err
	}, "reading", "an open turn", "session", w.sessionID, "turn", w.turn)
	return started, err
}

func (m *Manager) turnOrder(w *worker, started start_turn.Started, window core.WindowID) (*protocol.Turn, error) {
	turn := &protocol.Turn{Input: protocol.TurnInput{TurnID: w.turn.String(), TurnNumber: started.Number}}
	if !window.IsNone() {
		turn.Window = window.String()
	}
	for _, message := range started.Messages {
		images, err := m.inputImages(w.ctx, message.Images)
		if err != nil {
			return nil, err
		}
		turn.Input.Messages = append(turn.Input.Messages, protocol.InputMessage{
			MessageID: message.MessageID.String(),
			From:      message.From.String(),
			Text:      message.Text.String(),
			Images:    images,
		})
	}
	turn.Input.Missed = m.missedTurns(w, started.Lost, turn.Input.Messages)
	return turn, nil
}

// diedError is a turn's error when its runner is gone without a word on it.
type diedError struct{ err error }

func (e diedError) Error() string {
	if errors.Is(e.err, errGoneBefore) {
		return serverStopped
	}
	return "the process that ran the turn died: " + cmp.Or(e.err, errors.New("it exited")).Error()
}

// listen waits for the runner's word on the turn. Once the worker is to stop, the runner is told to, and killed if it
// doesn't. A runner of the last server may not have the turn yet, as that server died just before it could pass it on.
func (m *Manager) listen(w *worker, r *liveRunner) (said, error) {
	stopped := w.ctx.Done()
	var connected <-chan struct{}
	var late <-chan time.Time
	if r.adopted {
		connected, late = r.connected, time.After(m.cfg.ConnectTimeout)
	}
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
			return said{}, diedError{r.err}
		case <-connected:
			connected, late = nil, nil
			if err := m.giveAgain(w, r); err != nil {
				return said{}, err
			}
		case <-late:
			m.cfg.Log.Warn("a session's runner didn't connect after a restart, so it is killed", "session", w.sessionID)
			r.process.Kill()
			late = nil
		case <-m.leaving:
			return said{}, errAgain
		case <-stopped:
			if m.isLeaving() {
				return said{}, errAgain
			}
			stopped = nil
			m.mu.Lock()
			m.end(r)
			m.mu.Unlock()
		}
	}
}

func (m *Manager) giveAgain(w *worker, r *liveRunner) error {
	m.mu.Lock()
	has := r.has == r.turn
	m.mu.Unlock()
	if has {
		return nil
	}
	started, err := m.startedOf(w)
	if err != nil {
		return err
	}
	order, err := m.turnOrder(w, started, core.WindowID{})
	if err != nil {
		return err
	}
	return m.give(w, r, order)
}

func outcomeOf(o protocol.Outcome) end_turn.Outcome {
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

// endTurn records the turn's end, or a simpler one when it can't be recorded as it is: without an end the session would
// never start another turn.
func (m *Manager) endTurn(id events.SessionID, turnID events.TurnID, outcome end_turn.Outcome, by caller, also func(context.Context, *core.Queries) error) error {
	now := m.cfg.Now()
	store := m.cfg.Store.With(func(ctx context.Context, q *core.Queries) error {
		if err := q.DeleteOpenTurn(ctx, turnID.String()); err != nil {
			return err
		}
		return also(ctx, q)
	})
	end := func(outcome end_turn.Outcome) error {
		command, err := end_turn.Parse(id, turnID, outcome, now)
		if err != nil {
			return err
		}
		return m.record(m.ctx, func(ctx context.Context) error {
			return end_turn.Handle(ctx, store, by.actor, by.client, command)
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
	return err
}

func usage(u protocol.Usage) (events.Usage, error) {
	return events.NewUsage(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens)
}
