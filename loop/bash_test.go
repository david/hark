package loop

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"hark/events"
	"hark/executor"
	"hark/harktest"
	"hark/harktest/storetest"
	"hark/runner"
	"hark/runtimes"
)

// earlyCloser breaks the Turn contract: it closes its channel while its bash call still runs.
type earlyCloser struct{}

func (earlyCloser) Open(_ context.Context, _ runtimes.SessionSpec, tools runtimes.Tools) (runtimes.Session, error) {
	return earlySession{tools}, nil
}

type earlySession struct{ tools runtimes.Tools }

func (s earlySession) Turn(ctx context.Context, _ runtimes.TurnInput) (<-chan runtimes.Event, error) {
	out := make(chan runtimes.Event)
	started := make(chan struct{})
	go func() {
		close(started)
		s.tools.Bash(ctx, runtimes.BashCall{Command: "echo hi", Description: "Say hi"})
	}()
	go func() {
		defer close(out)
		<-started
		time.Sleep(50 * time.Millisecond)
		out <- runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn"}
	}()
	return out, nil
}

func (earlySession) Interrupt(context.Context) error { return nil }
func (earlySession) Close() error                    { return nil }

func inDir(dir string) events.SessionCreated {
	created := storetest.SessionCreated(sessionID)
	created.Cwd = storetest.Must(events.ParseDir(dir))
	return created
}

func TestABashResultIsRecordedBeforeTheTurnEndsEvenIfTheRuntimeClosesFirst(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, inDir(t.TempDir()))
	startOn(t, Config{
		Store:      store,
		NewID:      harktest.IDs(),
		Now:        time.Now,
		Log:        slog.New(slog.DiscardHandler),
		Middleware: []executor.Entry{{Sh: `sleep 0.5; echo '{"exitCode":0,"stdout":"hi\n","stderr":""}'`}},
		MaxOutput:  1 << 20,
	}, earlyCloser{})
	message(t, store, 1)

	await(t, store, "turn-ended.v1", 1)

	storetest.AssertSavedTypes(t, store, "session-created.v1", "message-received.v1", "turn-started.v1",
		"tool-call-requested.v1", "tool-call-completed.v1", "turn-ended.v1")
}

// slowToStop is a runner's server whose word to stop takes a while.
type slowToStop struct{ direct }

func (s slowToStop) Orders(ctx context.Context, turn string, obey func(runner.Order) error) error {
	return s.direct.Orders(ctx, turn, func(order runner.Order) error {
		if order.Type == runner.OrderStop {
			time.Sleep(500 * time.Millisecond)
		}
		return obey(order)
	})
}

func TestACommandOfAKilledSessionIsInterruptedHoweverLateItsRunnerKnows(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, inDir(t.TempDir()))
	var m *Manager
	started := make(chan struct{})
	m = startOn(t, Config{
		Store:      store,
		NewID:      harktest.IDs(),
		Now:        time.Now,
		Log:        slog.New(slog.DiscardHandler),
		Middleware: []executor.Entry{{Sh: "exec sleep 600"}},
		MaxOutput:  1 << 20,
		Launch: func(start runner.Start, note func(executor.ProcessID) error) (Process, error) {
			<-started
			if err := note(executor.ProcessID{}); err != nil {
				return nil, err
			}
			ctx, kill := context.WithCancel(context.Background())
			p := &inProcess{kill: kill, gone: make(chan struct{})}
			go func() {
				p.end(runner.Run(ctx, start, earlyCloser{}, os.Environ(), slog.New(slog.DiscardHandler), slowToStop{direct{m, start}}))
			}()
			return p, nil
		},
	}, nil)
	close(started)
	message(t, store, 1)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		m.mu.Lock()
		known := len(m.groups[session]) > 0
		m.mu.Unlock()
		if known {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the command didn't start")
		}
	}

	storetest.Given(t, store, events.SessionKilled{SessionID: session})

	if completed := string(await(t, store, "tool-call-completed.v1", 1)[0].Data); !strings.Contains(completed, `"exitCode":130,"stdout":"","stderr":"hark: interrupted"`) {
		t.Errorf("the command ended with %s", completed)
	}
	if ended := string(await(t, store, "turn-ended.v1", 1)[0].Data); !strings.Contains(ended, `"reason":"interrupted"`) {
		t.Errorf("the turn ended with %s", ended)
	}
}
