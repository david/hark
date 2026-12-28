package bind_runtime_session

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

func TestABindingIsRecordedInItsOpenTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())
	if err := bind(t, store); err != nil {
		t.Fatal(err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "runtime-session-bound.v1")
}

func TestABindingOutsideAnOpenTurnOrAfterAKillIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := bind(t, store); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("got %v, want ErrTurnNotOpen", err)
	}
	storetest.Given(t, store, started(), events.SessionKilled{SessionID: session})
	if err := bind(t, store); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}

func TestOnlyACopyOrAReplacementNamesWhatItWasCopiedFrom(t *testing.T) {
	for _, tc := range []struct {
		start, copyOf string
		allowed       bool
	}{
		{"new", "none", true},
		{"new", "x", false},
		{"checkpoint", "none", true},
		{"checkpoint", "x", false},
		{"replacement", "none", true},
		{"replacement", "x", true},
		{"copy", "x", true},
		{"copy", "none", false},
	} {
		if _, err := Parse(session, theTurn, "y", tc.start, tc.copyOf); (err == nil) != tc.allowed {
			t.Errorf("a %s start, copy of %s: got %v, want it allowed: %v", tc.start, tc.copyOf, err, tc.allowed)
		}
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func bind(t *testing.T, store *core.EventStore) error {
	t.Helper()
	command := storetest.Must(Parse(session, theTurn, "6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f", "new", "none"))
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}
