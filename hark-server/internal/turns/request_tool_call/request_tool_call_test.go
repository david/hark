package request_tool_call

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

func TestACallIsRecordedInItsOpenTurnWithItsEnvAndStdin(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())

	if err := request(t, store); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	want := `{"sessionId":"` + sessionID + `","turnId":"00000000-0000-7000-8000-000000000002","toolCallId":"00000000-0000-7000-8000-000000000003","command":"cat","description":"Echo the input","env":{"A":"1"},"stdin":""}`
	if got := string(saved[len(saved)-1].Data); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestACallOutsideAnOpenTurnIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := request(t, store); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("got %v, want ErrTurnNotOpen", err)
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000004"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func request(t *testing.T, store *core.EventStore) error {
	t.Helper()
	command := storetest.Must(Parse(session, theTurn, "00000000-0000-7000-8000-000000000003", "cat", "Echo the input", map[string]string{"A": "1"}, ""))
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}

func TestACallAfterTheSessionWasKilledIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(), events.SessionKilled{SessionID: session})
	if err := request(t, store); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "session-killed.v1")
}
