package append_assistant_text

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

func TestTextIsAppendedToAMessageOfTheOpenTurnPieceByPiece(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())

	for _, piece := range []string{"Hel", "lo"} {
		if err := appendText(t, store, piece); err != nil {
			t.Fatal(err)
		}
	}

	saved := storetest.Saved(t, store)
	want := `{"sessionId":"` + sessionID + `","turnId":"00000000-0000-7000-8000-000000000002","messageId":"00000000-0000-7000-8000-000000000004","text":"lo"}`
	if got := saved[len(saved)-1]; got.Type != "assistant-text-appended.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want %s", got.Type, got.Data, want)
	}
}

func TestTextOutsideAnOpenTurnIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := appendText(t, store, "x"); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("before the turn: got %v, want ErrTurnNotOpen", err)
	}
	storetest.Given(t, store, started(), ended())
	if err := appendText(t, store, "x"); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("after the turn: got %v, want ErrTurnNotOpen", err)
	}
}

func TestTextForACompletedMessageIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(), completed())
	if err := appendText(t, store, "late"); !errors.Is(err, ErrMessageCompleted) {
		t.Errorf("got %v, want ErrMessageCompleted", err)
	}
	thinking := storetest.Must(Parse(session, theTurn, reply, "late", true))
	if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), thinking); !errors.Is(err, ErrMessageCompleted) {
		t.Errorf("thinking: got %v, want ErrMessageCompleted", err)
	}
}

func TestThinkingIsAppendedAsItsOwnEvent(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started())
	if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), storetest.Must(Parse(session, theTurn, reply, "hmm", true))); err != nil {
		t.Fatal(err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "assistant-thinking-appended.v1")
}

func TestTextAfterTheSessionWasKilledIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(), events.SessionKilled{SessionID: session})
	if err := appendText(t, store, "x"); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}

func TestEmptyTextIsRefused(t *testing.T) {
	if _, err := Parse(session, theTurn, reply, "", true); err == nil {
		t.Error("an empty piece was accepted")
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func ended() events.TurnEnded {
	return storetest.TurnEnded(session, theTurn)
}

func completed() events.AssistantMessageCompleted {
	return events.AssistantMessageCompleted{
		SessionID:        session,
		TurnID:           theTurn,
		MessageID:        reply,
		RuntimeMessageID: storetest.Must(events.ParseRuntimeMessageID("msg_1")),
		Model:            storetest.Must(events.ParseModelName("opus")),
		Usage:            events.NoUsage(),
		StopReason:       storetest.Must(events.ParseStopReason("end_turn")),
	}
}

func appendText(t *testing.T, store *core.EventStore, text string) error {
	t.Helper()
	command, err := Parse(session, theTurn, reply, text, false)
	if err != nil {
		t.Fatal(err)
	}
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}
