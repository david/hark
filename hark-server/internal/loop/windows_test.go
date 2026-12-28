package loop

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

func (m *Manager) awaitWindows(t *testing.T, when string, want int) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		m.mu.Lock()
		got := len(m.windows)
		m.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d messages' windows are remembered after 30s, want %d", when, got, want)
		}
	}
}

func TestAMessagesWindowIsForgottenOnceNoTurnCanStartWithIt(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	hold := make(chan struct{})
	m := start(t, store, func(ctx context.Context, in protocol.TurnInput, out chan<- runner.Event) {
		if in.TurnNumber == 2 {
			select {
			case <-hold:
			case <-ctx.Done():
			}
		}
		replying(ctx, in, out)
	})
	window := storetest.Must(core.ParseWindowID("11111111-1111-4111-8111-111111111111"))
	send := func(n int) {
		t.Helper()
		id := storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", n)))
		if err := m.SendFrom(window, session, id, func() error { message(t, store, n); return nil }); err != nil {
			t.Fatal(err)
		}
	}

	send(1)
	await(t, store, "turn-ended.v1", 1)
	m.awaitWindows(t, "after a turn", 0)

	refused := errors.New("refused")
	id := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000099"))
	if err := m.SendFrom(window, session, id, func() error { return refused }); err != refused {
		t.Errorf("got %v, want the refusal", err)
	}
	m.awaitWindows(t, "after a refused send", 0)

	send(2)
	await(t, store, "turn-started.v1", 2)
	send(3)
	m.awaitWindows(t, "while a message waits", 1)
	storetest.Given(t, store, events.SessionKilled{SessionID: session})
	m.awaitWindows(t, "after a kill", 0)
	close(hold)
}

func TestAnArchivedSessionsQueuedMessageKeepsItsWindow(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.SessionArchived{SessionID: session})
	m := start(t, store, blocking)
	window := storetest.Must(core.ParseWindowID("11111111-1111-4111-8111-111111111111"))
	id := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
	if err := m.SendFrom(window, session, id, func() error { message(t, store, 1); return nil }); err != nil {
		t.Fatal(err)
	}
	m.archived(session)
	m.awaitWindows(t, "archived", 1)
	storetest.Given(t, store, events.SessionUnarchived{SessionID: session})
	await(t, store, "turn-started.v1", 1)
	m.awaitWindows(t, "unarchived", 0)
}
