package loop

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/processes"
)

const runnerStopTimeout = 100 * time.Millisecond

// holdRunner starts a session's turn in a runner that the test plays itself.
func holdRunner(t *testing.T) (*Manager, *core.EventStore, protocol.Start, *inProcess) {
	t.Helper()
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	starts := make(chan protocol.Start, 1)
	ctx, kill := context.WithCancel(context.Background())
	p := &inProcess{kill: kill, gone: make(chan struct{})}
	context.AfterFunc(ctx, func() { p.end(errors.New("it crashed")) })
	m := startOn(t, Config{
		Store:       store,
		NewID:       harktest.IDs(),
		Now:         time.Now,
		Log:         slog.New(slog.DiscardHandler),
		StopTimeout: runnerStopTimeout,
		Launch: func(start protocol.Start, note func(processes.ProcessID) error) (Process, error) {
			if err := note(processes.ProcessID{}); err != nil {
				return nil, err
			}
			starts <- start
			return p, nil
		},
	}, nil)
	t.Cleanup(kill)
	message(t, store, 1)
	select {
	case start := <-starts:
		await(t, store, "turn-started.v1", 1)
		return m, store, start, p
	case <-time.After(30 * time.Second):
		t.Fatal("no runner was started")
	}
	panic("unreachable")
}

// nextTurn is the turn that the runner is given after last.
func nextTurn(t *testing.T, m *Manager, start protocol.Start, last string) string {
	t.Helper()
	var turn string
	got := errors.New("got it")
	err := m.Orders(t.Context(), start.ID, start.Secret, last, func(order protocol.Order) error {
		if order.Type != protocol.OrderTurn {
			return nil
		}
		turn = order.Turn.Input.TurnID
		return got
	})
	if err != got {
		t.Fatal(err)
	}
	return turn
}

func TestARecordThatComesAgainIsRecordedOnce(t *testing.T) {
	m, store, start, p := holdRunner(t)
	record := protocol.Record{Seq: 1, Type: protocol.RecordText, TurnID: nextTurn(t, m, start, ""), MessageID: "00000000-0000-7000-9000-000000000200", Text: "so far"}
	for range 2 {
		if err := m.Record(t.Context(), start.ID, start.Secret, record); err != nil {
			t.Fatal(err)
		}
	}
	p.Kill()
	ended := string(await(t, store, "turn-ended.v1", 1)[0].Data)
	if !strings.Contains(ended, `"reason":"error","errors":["the process that ran the turn died: it crashed"]`) || !strings.Contains(ended, `"prompt":"received"`) {
		t.Errorf("the turn ended with %s", ended)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "message-received.v1", "turn-started.v1", "assistant-text-appended.v1", "turn-ended.v1")
}

func TestOnlyARunnerWithItsSecretIsServed(t *testing.T) {
	m, _, start, p := holdRunner(t)
	defer p.Kill()
	for _, who := range [][2]string{{start.ID, ""}, {start.ID, "wrong"}, {"other", start.Secret}} {
		if err := m.Record(t.Context(), who[0], who[1], protocol.Record{Seq: 1}); err != ErrUnknownRunner {
			t.Errorf("a record from %q: got %v", who, err)
		}
		if err := m.Orders(t.Context(), who[0], who[1], "", func(protocol.Order) error { t.Error("got an order"); return nil }); err != ErrUnknownRunner {
			t.Errorf("orders for %q: got %v", who, err)
		}
	}
}

func TestARecordOfAnotherTurnIsRefused(t *testing.T) {
	m, _, start, p := holdRunner(t)
	defer p.Kill()
	nextTurn(t, m, start, "")
	for i, kind := range []string{protocol.RecordText, protocol.RecordTurnEnded} {
		record := protocol.Record{Seq: int64(i + 1), Type: kind, TurnID: "00000000-0000-7000-9000-000000000999", MessageID: "00000000-0000-7000-9000-000000000200", Text: "late", Outcome: &protocol.Outcome{StopReason: "none"}}
		if err := m.Record(t.Context(), start.ID, start.Secret, record); !errors.As(err, &protocol.Refused{}) {
			t.Errorf("%s: got %v, want a refusal", kind, err)
		}
	}
}

// closedOnce takes no turn in the first session it opens, as Claude Code's does once its process stopped.
type closedOnce struct {
	mu     sync.Mutex
	opened []protocol.Session
	always bool
}

type closedSession struct {
	fakeSession
	closed bool
}

func (c *closedOnce) Open(_ context.Context, spec protocol.Session, _ runner.Host) (runner.Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opened = append(c.opened, spec)
	return closedSession{fakeSession{turn: replying}, c.always || len(c.opened) == 1}, nil
}

func (s closedSession) Turn(ctx context.Context, in protocol.TurnInput) (<-chan runner.Event, error) {
	if s.closed {
		return nil, runner.ErrClosed
	}
	return s.fakeSession.Turn(ctx, in)
}

func TestATurnGoesToANewRunnerWhenTheRuntimeOfTheOldOneTakesNoMore(t *testing.T) {
	for name, tc := range map[string]struct {
		always bool
		want   string
	}{
		"the next one does":    {false, `"reason":"completed","errors":[]`},
		"the next one neither": {true, `"reason":"error","errors":["the runtime session is closed"]`},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			runtime := &closedOnce{always: tc.always}
			startWith(t, store, runtime)
			message(t, store, 1)
			if ended := string(await(t, store, "turn-ended.v1", 1)[0].Data); !strings.Contains(ended, tc.want) {
				t.Errorf("the turn ended with %s", ended)
			}
			runtime.mu.Lock()
			defer runtime.mu.Unlock()
			if len(runtime.opened) != 2 {
				t.Errorf("%d runners opened the runtime, want 2", len(runtime.opened))
			}
			storetest.AssertSavedTypes(t, store, "session-created.v1", "message-received.v1", "turn-started.v1", "turn-ended.v1")
		})
	}
}

func TestARunnerThatIgnoresStopIsKilledAndItsTurnEnds(t *testing.T) {
	for name, stop := range map[string]func(*testing.T, *Manager, *core.EventStore){
		"the server stops": func(_ *testing.T, m *Manager, _ *core.EventStore) { m.Stop() },
		"the session is killed": func(t *testing.T, _ *Manager, store *core.EventStore) {
			storetest.Given(t, store, events.SessionKilled{SessionID: session})
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, store, _, p := holdRunner(t)
			began := time.Now()
			stop(t, m, store)
			ended := string(await(t, store, "turn-ended.v1", 1)[0].Data)
			if want := map[string]string{"the server stops": serverStopped}[name]; !strings.Contains(ended, want) || strings.Contains(ended, "died") {
				t.Errorf("the turn ended with %s", ended)
			}
			if took := time.Since(began); took < runnerStopTimeout {
				t.Errorf("it was killed after %s, want it to have %s", took, runnerStopTimeout)
			}
			p.Wait()
		})
	}
}

func TestAnInterruptAfterTheRunnersLastWordStopsNoOtherTurn(t *testing.T) {
	m, store, start, p := holdRunner(t)
	defer p.Kill()
	first := nextTurn(t, m, start, "")
	message(t, store, 2)
	if err := m.Record(t.Context(), start.ID, start.Secret, protocol.Record{Seq: 1, Type: protocol.RecordTurnEnded, TurnID: first, Outcome: &protocol.Outcome{StopReason: "end_turn", Received: true}}); err != nil {
		t.Fatal(err)
	}
	await(t, store, "turn-started.v1", 2)
	second := nextTurn(t, m, start, first)
	for !m.Interrupt(t.Context(), session, core.UserActor(), core.NoClient()) {
		time.Sleep(time.Millisecond)
	}
	got := errors.New("got it")
	err := m.Orders(t.Context(), start.ID, start.Secret, second, func(order protocol.Order) error {
		if order.Type == protocol.OrderWelcome {
			return nil
		}
		if order.Type != protocol.OrderInterrupt || order.TurnID != second {
			t.Errorf("got %+v, want an interrupt of %s", order, second)
		}
		return got
	})
	if err != got {
		t.Error(err)
	}
	if ended := string(await(t, store, "turn-ended.v1", 1)[0].Data); !strings.Contains(ended, `"turnId":"`+first+`","reason":"completed"`) {
		t.Errorf("the first turn ended with %s", ended)
	}
}

func TestAnInterruptOnceTheEndIsDecidedFindsNoTurn(t *testing.T) {
	m, _, _, p := holdRunner(t)
	defer p.Kill()
	w := m.worker(session)
	if by := m.ending(w); by != nil {
		t.Fatalf("stopped by %v", by)
	}
	if m.Interrupt(t.Context(), session, core.UserActor(), core.NoClient()) {
		t.Error("an interrupt after the turn's end was decided says that it stopped the turn")
	}
}
