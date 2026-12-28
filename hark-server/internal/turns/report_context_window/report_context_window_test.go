package report_context_window

import (
	"errors"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	theTurn = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000002"))
)

func TestAContextWindowIsRecordedInItsOpenTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())
	if err := report(t, store); err != nil {
		t.Fatal(err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "context-window-reported.v1")
}

func TestAContextWindowOutsideAnOpenTurnOrAfterAKillIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := report(t, store); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("got %v, want ErrTurnNotOpen", err)
	}
	storetest.Given(t, store, started(), events.SessionKilled{SessionID: session})
	if err := report(t, store); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}

func TestAnInvalidContextWindowIsRefused(t *testing.T) {
	for _, c := range []struct {
		model  string
		window int64
	}{{"claude-opus-4-7", 0}, {"", 200000}} {
		if _, err := Parse(session, theTurn, c.model, c.window); err == nil {
			t.Errorf("Parse(%q, %d) succeeded, want an error", c.model, c.window)
		}
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func report(t *testing.T, store *core.EventStore) error {
	t.Helper()
	command := storetest.Must(Parse(session, theTurn, "claude-opus-4-7", 1000000))
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}
