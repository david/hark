package complete_assistant_message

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
	reply   = storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000004"))
)

func TestAMessageIsCompletedOnceWithItsModelUsageAndStopReason(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())

	if err := complete(t, store); err != nil {
		t.Fatal(err)
	}
	if err := complete(t, store); !errors.Is(err, ErrMessageCompleted) {
		t.Errorf("the second completion: got %v, want ErrMessageCompleted", err)
	}

	saved := storetest.Saved(t, store)
	want := `{"sessionId":"` + sessionID + `","turnId":"00000000-0000-7000-8000-000000000002","messageId":"00000000-0000-7000-8000-000000000004","runtimeMessageId":"msg_1","model":"opus","usage":{"inputTokens":1,"outputTokens":2,"cacheReadTokens":3,"cacheCreationTokens":4},"stopReason":"end_turn"}`
	if got := saved[len(saved)-1]; got.Type != "assistant-message-completed.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want %s", got.Type, got.Data, want)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "assistant-message-completed.v1")
}

func TestACompletionOutsideAnOpenTurnIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := complete(t, store); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("got %v, want ErrTurnNotOpen", err)
	}
}

func TestACompletionAfterTheSessionWasKilledIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(), events.SessionKilled{SessionID: session})
	if err := complete(t, store); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func complete(t *testing.T, store *core.EventStore) error {
	t.Helper()
	command, err := Parse(session, theTurn, reply, "msg_1", "opus", storetest.Must(events.NewUsage(1, 2, 3, 4)), "end_turn")
	if err != nil {
		t.Fatal(err)
	}
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}
