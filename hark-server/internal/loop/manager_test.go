package loop

import (
	"context"
	"fmt"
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
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var session = storetest.Must(events.ParseSessionID(sessionID))

type fakeRuntime struct {
	turn      func(ctx context.Context, in protocol.TurnInput, events chan<- runner.Event)
	interrupt chan struct{}
}

func (r fakeRuntime) Open(context.Context, protocol.Session, runner.Host) (runner.Session, error) {
	return fakeSession(r), nil
}

type fakeSession fakeRuntime

func (s fakeSession) Turn(ctx context.Context, in protocol.TurnInput) (<-chan runner.Event, error) {
	events := make(chan runner.Event)
	go func() {
		defer close(events)
		s.turn(ctx, in, events)
	}()
	return events, nil
}

func (s fakeSession) Interrupt(context.Context) error {
	if s.interrupt != nil {
		close(s.interrupt)
	}
	return nil
}

func (fakeSession) Close() error { return nil }

func replying(ctx context.Context, _ protocol.TurnInput, events chan<- runner.Event) {
	select {
	case events <- runner.Event{Type: runner.TurnResult, StopReason: "end_turn"}:
	case <-ctx.Done():
	}
}

func blocking(ctx context.Context, _ protocol.TurnInput, _ chan<- runner.Event) {
	<-ctx.Done()
}

func start(t *testing.T, store *core.EventStore, turn func(context.Context, protocol.TurnInput, chan<- runner.Event)) *Manager {
	t.Helper()
	return startWith(t, store, fakeRuntime{turn: turn})
}

func startWith(t *testing.T, store *core.EventStore, runtime runner.Runtime) *Manager {
	t.Helper()
	return startOn(t, Config{
		Store: store,
		NewID: harktest.IDs(),
		Now:   time.Now,
		Log:   slog.New(slog.DiscardHandler),
	}, runtime)
}

func message(t *testing.T, store *core.EventStore, n int) {
	t.Helper()
	id := storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", n)))
	storetest.Given(t, store, events.MessageReceived{
		SessionID: session,
		MessageID: id,
		From:      storetest.Must(events.ParseSender("user")),
		Text:      storetest.Must(events.ParseMessageText("hi")),
		Images:    events.NoImages(),
	})
}

func await(t *testing.T, store *core.EventStore, eventType string, n int) []core.StoredEvent {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		got, _, err := store.Read(t.Context(), core.Query{{Types: []string{eventType}}}, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d %s events after 30s, want %d", len(got), eventType, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStoppingTheManagerEndsARunningTurnWithAnError(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := start(t, store, blocking)
	message(t, store, 1)
	await(t, store, "turn-started.v1", 1)

	m.Stop()

	ended := await(t, store, "turn-ended.v1", 1)
	if !strings.Contains(string(ended[0].Data), `"reason":"error","errors":["the server stopped during the turn"]`) {
		t.Errorf("got %s", ended[0].Data)
	}
}

func TestMessagesArrivingDuringTurnsAreEachConsumedOnceWithOneTurnAtATime(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	start(t, store, replying)

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() { message(t, store, i) })
	}
	wg.Wait()

	deadline := time.Now().Add(30 * time.Second)
	for {
		saved := storetest.Saved(t, store)
		consumed, open := map[string]int{}, false
		for _, event := range saved {
			switch event.Type {
			case "turn-started.v1":
				if open {
					t.Fatalf("a turn started while another was open: %s", event.Data)
				}
				open = true
				started := storetest.Must(core.Decode[events.TurnStarted](event.Data))
				for _, id := range started.MessageIDs.IDs() {
					consumed[id.String()]++
				}
			case "turn-ended.v1":
				open = false
			}
		}
		if len(consumed) == 50 && !open {
			for id, n := range consumed {
				if n != 1 {
					t.Errorf("message %s consumed %d times", id, n)
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of 50 messages consumed after 30s", len(consumed))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestInterruptingAnIdleSessionDoesNothing(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := start(t, store, replying)

	if m.Interrupt(t.Context(), session, core.UserActor(), core.NoClient()) {
		t.Error("got true, want false")
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1")
}

func TestAnInterruptBeforeTheTurnStartsLeavesItsMessagesPending(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := start(t, store, replying)
	// The second send waits for the manager's first pass, whose recovery would end the turn run below.
	m.wake <- struct{}{}
	m.wake <- struct{}{}
	w := m.newWorker(session, storetest.Must(events.NewTurnID(harktest.IDs()())))
	m.mu.Lock()
	m.workers[session] = w
	m.mu.Unlock()
	message(t, store, 1)

	if m.Interrupt(t.Context(), session, core.UserActor(), core.NoClient()) {
		t.Error("an interrupt before the turn started reported a turn")
	}
	m.runTurn(w)
	m.finished(w)

	ended := await(t, store, "turn-ended.v1", 1)
	if !strings.Contains(string(ended[0].Data), `"reason":"completed"`) {
		t.Errorf("the turn ended with %s, want it run normally", ended[0].Data)
	}
}

func TestInterruptingARunningTurnEndsItAsInterruptedByTheCaller(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	interrupt := make(chan struct{})
	m := startWith(t, store, fakeRuntime{interrupt: interrupt, turn: func(ctx context.Context, _ protocol.TurnInput, events chan<- runner.Event) {
		<-interrupt
		events <- runner.Event{Type: runner.TurnResult, StopReason: "interrupted"}
	}})
	message(t, store, 1)
	await(t, store, "turn-started.v1", 1)

	for !m.Interrupt(t.Context(), session, session.Actor(), core.NoClient()) {
		time.Sleep(time.Millisecond)
	}

	ended := await(t, store, "turn-ended.v1", 1)
	if !strings.Contains(string(ended[0].Data), `"reason":"interrupted","errors":[],"stopReason":"interrupted"`) || string(ended[0].Metadata) != `{"actor":"session:`+sessionID+`","client":"none"}` {
		t.Errorf("got %s %s", ended[0].Data, ended[0].Metadata)
	}
}

func TestATurnCutOffByACrashEndsWithAnErrorAndTheNextTurnTakesWhatArrived(t *testing.T) {
	store := storetest.NewStore(t)
	cutOff := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000100"))
	first := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	message(t, store, 1)
	storetest.Given(t, store,
		events.TurnStarted{SessionID: session, TurnID: cutOff, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{first}))},
		events.ToolCallRequested{
			SessionID:   session,
			TurnID:      cutOff,
			ToolCallID:  storetest.Must(events.ParseToolCallID("00000000-0000-7000-9000-000000000101")),
			Command:     storetest.Must(events.ParseCommand("touch ran")),
			Description: storetest.Must(events.ParseDescription("Create the file ran")),
			Env:         storetest.Must(events.NewEnv(nil)),
			Stdin:       events.NewText(""),
		},
	)
	message(t, store, 2)
	var mu sync.Mutex
	var inputs []protocol.TurnInput
	start(t, store, func(ctx context.Context, in protocol.TurnInput, events chan<- runner.Event) {
		mu.Lock()
		inputs = append(inputs, in)
		mu.Unlock()
		replying(ctx, in, events)
	})

	ended := await(t, store, "turn-ended.v1", 2)

	if !strings.Contains(string(ended[0].Data), `"turnId":"`+cutOff.String()+`","reason":"error","errors":["the server stopped during the turn"]`) {
		t.Errorf("the cut-off turn ended with %s", ended[0].Data)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(inputs) != 1 || inputs[0].TurnNumber != 2 || len(inputs[0].Messages) != 1 || inputs[0].Messages[0].MessageID != "00000000-0000-7000-9000-000000000002" {
		t.Errorf("the next turn got %+v, want only the message that arrived during the cut-off turn", inputs)
	}
	requested, _, err := store.Read(t.Context(), core.Query{{Types: []string{"tool-call-requested.v1"}}}, 0, 0)
	if err != nil || len(requested) != 1 {
		t.Errorf("got %d tool calls, %v; want the cut-off one only", len(requested), err)
	}
}
