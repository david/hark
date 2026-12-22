package record_compaction

import (
	"errors"
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
	"hark/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	theTurn = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000002"))
)

func TestACompactionIsRecordedInItsOpenTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())
	if err := compact(t, store); err != nil {
		t.Fatal(err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "session-compacted.v1")
}

func TestACompactionOutsideAnOpenTurnOrAfterAKillIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := compact(t, store); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("got %v, want ErrTurnNotOpen", err)
	}
	storetest.Given(t, store, started(), events.SessionKilled{SessionID: session})
	if err := compact(t, store); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func compact(t *testing.T, store *core.EventStore) error {
	t.Helper()
	command := storetest.Must(Parse(session, theTurn, "auto", 155000))
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}
