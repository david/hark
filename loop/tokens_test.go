package loop

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"hark/events"
	"hark/harktest"
	"hark/harktest/storetest"
	"hark/runtimes"
)

func TestARuntimeThatCannotOpenLeavesTheSessionsOtherTokens(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := Start(t.Context(), Config{
		Store:    store,
		Runtimes: map[events.RuntimeName]runtimes.Runtime{storetest.Must(events.ParseRuntimeName("scripted")): unopenable{}},
		NewID:    harktest.IDs(),
		Now:      time.Now,
		Log:      slog.New(slog.DiscardHandler),
	})
	t.Cleanup(m.Stop)
	m.mu.Lock()
	token := m.tokens.issue(session)
	m.mu.Unlock()

	message(t, store, 1)
	await(t, store, "turn-ended.v1", 1)

	if id, ok := m.SessionFor(token); !ok || id != session {
		t.Error("a token of the session's was revoked")
	}
	if len(m.tokens.bySum) != 1 {
		t.Errorf("%d tokens are left, want 1", len(m.tokens.bySum))
	}
}

type unopenable struct{}

func (unopenable) Open(context.Context, runtimes.SessionSpec, runtimes.Tools) (runtimes.Session, error) {
	return nil, context.DeadlineExceeded
}
