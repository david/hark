// Package runner is what a runner is made of: a program calls Main with a Runtime of its own. It and the packages below it use
// only the standard library.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-runner/protocol"
)

const (
	interruptTimeout = 5 * time.Second
	// lastPatience is how long a runner that was told to stop goes on without a server.
	lastPatience  = 30 * time.Second
	shortestPause = 20 * time.Millisecond
	longestPause  = time.Second
)

// Server is what a runner needs of the server.
type Server interface {
	// Orders passes on what the server orders, as it comes. turn is the last turn that the runner was given, which the
	// server then doesn't give again. It returns once obey fails, ctx ends or the server is gone.
	Orders(ctx context.Context, turn string, obey func(protocol.Order) error) error
	// Record returns once the server has recorded it, or fails with protocol.Refused or protocol.Failed when it answered
	// that it didn't. After any other error nobody knows whether it did.
	Record(ctx context.Context, record protocol.Record) error
}

// ErrDismissed is Orders' or Record's error when there is no server that the runner could ever go on with.
var ErrDismissed = errors.New("no server knows this runner any more")

type runner struct {
	start   protocol.Start
	runtime Runtime
	env     []string
	server  Server
	log     *slog.Logger
	// leave ends the runner, with why if it can't go on.
	leave context.CancelCauseFunc

	mu   sync.Mutex
	turn *turn
	// away is since when the runner has no server, zero while it has one.
	away     time.Time
	patience time.Duration

	// Only the goroutine that runs the turns uses these.
	opened  bool
	session Session

	outbox outbox
}

var errStop = errors.New("the server stops the runner")

// Run obeys the server until it says to stop, stays away for too long, or the runtime takes no more turns. env is what
// the server's commands and runtimes inherit.
func Run(ctx context.Context, start protocol.Start, runtime Runtime, env []string, log *slog.Logger, server Server) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	r := &runner{
		start:    start,
		runtime:  runtime,
		env:      bash.SessionEnv(bash.CommandEnv(env, start.HarkPath, start.Socket), start.Session.SessionID, start.Token, start.Parent),
		server:   server,
		log:      log,
		leave:    leave,
		patience: time.Duration(start.PatienceMs) * time.Millisecond,
		outbox:   outbox{filled: make(chan struct{}, 1)},
	}
	turns := make(chan *turn, 1)
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		for t := range turns {
			r.runTurn(t)
		}
		if r.session != nil {
			if err := r.session.Close(); err != nil {
				log.Error("closing a runtime session failed", "session", start.Session.SessionID, "err", err)
			}
		}
	}()
	sent := make(chan struct{})
	finish := make(chan struct{})
	go func() {
		defer close(sent)
		r.send(finish)
	}()
	err := r.obey(ctx, turns)
	if errors.Is(err, errStop) {
		r.mu.Lock()
		r.patience = min(r.patience, lastPatience)
		r.mu.Unlock()
		err = nil
	}
	leave(err)
	close(turns)
	<-ran
	close(finish)
	<-sent
	if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
		return cause
	}
	return nil
}

// obey takes orders until the runner is to leave. A server that goes away may come back, or another in its place.
func (r *runner) obey(ctx context.Context, turns chan<- *turn) error {
	pause := shortestPause
	for {
		err := r.server.Orders(ctx, r.lastTurn(), func(order protocol.Order) error {
			pause = shortestPause
			r.reached()
			switch order.Type {
			case protocol.OrderTurn:
				if order.Turn == nil || order.Turn.Input.TurnID == r.lastTurn() {
					return nil
				}
				t := newTurn(ctx, r, *order.Turn)
				r.mu.Lock()
				r.turn = t
				r.mu.Unlock()
				turns <- t
			case protocol.OrderInterrupt:
				if t := r.current(); t != nil && t.id == order.TurnID {
					t.interrupt()
				}
			case protocol.OrderStop:
				return errStop
			}
			return nil
		})
		if errors.Is(err, errStop) || ctx.Err() != nil {
			return err
		}
		if err := r.again(ctx, err, &pause); err != nil {
			return err
		}
	}
}

func (r *runner) reached() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.away = time.Time{}
}

func (r *runner) connected() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.away.IsZero()
}

// again waits before the server is tried once more, or fails when that has no more use.
func (r *runner) again(ctx context.Context, err error, pause *time.Duration) error {
	if errors.Is(err, ErrDismissed) {
		return err
	}
	r.mu.Lock()
	if r.away.IsZero() {
		r.away = time.Now()
	}
	away, patience := time.Since(r.away), r.patience
	r.mu.Unlock()
	if away >= patience {
		return fmt.Errorf("no server for %s: %w", patience, err)
	}
	select {
	case <-time.After(*pause):
	case <-ctx.Done():
	}
	*pause = min(2**pause, longestPause)
	return nil
}

func (r *runner) current() *turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turn
}

func (r *runner) lastTurn() string {
	if t := r.current(); t != nil {
		return t.id
	}
	return ""
}

// outbox holds the records that the server hasn't answered yet, so that the runtime goes on while there is no server. It
// can't grow for long: no command starts before its request is recorded.
type outbox struct {
	mu      sync.Mutex
	seq     int64
	waiting []unsent
	filled  chan struct{}
}

type unsent struct {
	record protocol.Record
	answer chan error
}

// post adds a record and returns where its answer will come.
func (r *runner) post(record protocol.Record) <-chan error {
	answer := make(chan error, 1)
	o := &r.outbox
	o.mu.Lock()
	o.seq++
	record.Seq = o.seq
	o.waiting = append(o.waiting, unsent{record, answer})
	o.mu.Unlock()
	select {
	case o.filled <- struct{}{}:
	default:
	}
	return answer
}

func (r *runner) record(record protocol.Record) error { return <-r.post(record) }

// send sends the records one at a time, so that the server gets them in order. It isn't cut short when the runner stops:
// what happened before is still recorded. It returns once finish is closed and nothing waits.
func (r *runner) send(finish <-chan struct{}) {
	o := &r.outbox
	var lost error
	for {
		o.mu.Lock()
		waiting := o.waiting
		o.waiting = nil
		o.mu.Unlock()
		for _, u := range waiting {
			if lost == nil {
				err := r.sendOne(u.record)
				if err != nil && !errors.As(err, &protocol.Refused{}) && !errors.As(err, &protocol.Failed{}) {
					lost = err
					r.leave(err)
				}
				u.answer <- err
				continue
			}
			u.answer <- lost
		}
		if len(waiting) > 0 {
			continue
		}
		select {
		case <-o.filled:
		case <-finish:
			return
		}
	}
}

func (r *runner) sendOne(record protocol.Record) error {
	pause := shortestPause
	for {
		err := r.server.Record(context.Background(), record)
		if err == nil || errors.As(err, &protocol.Refused{}) || errors.As(err, &protocol.Failed{}) {
			r.reached()
			return err
		}
		if err := r.again(context.Background(), err, &pause); err != nil {
			return err
		}
	}
}

// Refusing is the runtime of a runner that can't do its work. Its first turn fails with err, which is how the user gets to
// know, and the server gives that turn's messages again to the next runner.
func Refusing(err error) Runtime { return refusing{err} }

type refusing struct{ err error }

func (r refusing) Open(context.Context, protocol.Session, Host) (Session, error) {
	return nil, r.err
}

// open opens the runtime session with the first turn, so that what goes wrong is that turn's error.
func (r *runner) open(ctx context.Context) error {
	if r.opened {
		return nil
	}
	r.opened = true
	session, err := r.runtime.Open(ctx, r.start.Session, r)
	if err != nil {
		return err
	}
	r.session = session
	return nil
}

func (r *runner) Started(group int) {
	r.record(protocol.Record{Type: protocol.RecordProcessStarted, Group: group})
}
