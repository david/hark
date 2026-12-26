package runner

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"hark/runtimes"
)

const interruptTimeout = 5 * time.Second

type runner struct {
	start   Start
	runtime runtimes.Runtime
	env     []string
	server  Server
	log     *slog.Logger
	// leave ends the runner, with why if it can't go on.
	leave context.CancelCauseFunc

	mu   sync.Mutex
	turn *turn

	// Only the goroutine that runs the turns uses these.
	opened  bool
	session runtimes.Session

	recording sync.Mutex
	seq       int64
}

var errStop = errors.New("the server stops the runner")

// Run obeys the server until it says to stop, is gone, or the runtime takes no more turns. env is what the server's
// commands and runtimes inherit.
func Run(ctx context.Context, start Start, runtime runtimes.Runtime, env []string, log *slog.Logger, server Server) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	r := &runner{start: start, runtime: runtime, env: SessionEnv(CommandEnv(env, start.HarkPath, start.Socket), start.Session.SessionID, start.Token, start.Parent), server: server, log: log, leave: leave}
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
	err := server.Orders(ctx, func(order Order) error {
		switch order.Type {
		case OrderTurn:
			t := newTurn(ctx, r, *order.Turn)
			r.mu.Lock()
			r.turn = t
			r.mu.Unlock()
			turns <- t
		case OrderInterrupt:
			if t := r.current(); t != nil && t.id == order.TurnID {
				t.interrupt()
			}
		case OrderStop:
			return errStop
		}
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	leave(err)
	close(turns)
	<-ran
	if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
		return cause
	}
	return nil
}

func (r *runner) current() *turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turn
}

// record sends one record at a time, so that they reach the server in order. It isn't cut short when the runner stops:
// what happened before is still recorded.
func (r *runner) record(record Record) error {
	r.recording.Lock()
	defer r.recording.Unlock()
	r.seq++
	record.Seq = r.seq
	err := r.server.Record(context.Background(), record)
	if err != nil && !errors.As(err, &Refused{}) && !errors.As(err, &Failed{}) {
		r.leave(err)
	}
	return err
}

// open opens the runtime session with the first turn, so that what goes wrong is that turn's error.
func (r *runner) open(ctx context.Context) error {
	if r.opened {
		return nil
	}
	r.opened = true
	spec := r.start.Session
	spec.Started = func(group int) { r.record(Record{Type: RecordProcessStarted, Group: group}) }
	session, err := r.runtime.Open(ctx, spec, r)
	if err != nil {
		return err
	}
	r.session = session
	return nil
}
