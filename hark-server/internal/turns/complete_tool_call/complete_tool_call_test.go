package complete_tool_call

import (
	"errors"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	theTurn = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000002"))
	theCall = storetest.Must(events.ParseToolCallID("00000000-0000-7000-8000-000000000003"))
)

func TestAResultCompletesItsRequestedCallOnce(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started(), requested())

	if err := complete(t, store); err != nil {
		t.Fatal(err)
	}
	if err := complete(t, store); !errors.Is(err, ErrCallFinished) {
		t.Errorf("the second result: got %v, want ErrCallFinished", err)
	}

	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "tool-call-requested.v1", "tool-call-completed.v1")
}

func TestAResultForAnUnknownCallOrOutsideItsTurnIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := complete(t, store); !errors.Is(err, ErrTurnNotOpen) {
		t.Errorf("got %v, want ErrTurnNotOpen", err)
	}
	storetest.Given(t, store, started())
	if err := complete(t, store); !errors.Is(err, ErrUnknownCall) {
		t.Errorf("got %v, want ErrUnknownCall", err)
	}
}

func started() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000004"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func requested() events.ToolCallRequested {
	return events.ToolCallRequested{
		SessionID:   session,
		TurnID:      theTurn,
		ToolCallID:  theCall,
		Command:     storetest.Must(events.ParseCommand("pwd")),
		Description: storetest.Must(events.ParseDescription("Show the directory")),
		Env:         storetest.Must(events.NewEnv(nil)),
		Stdin:       events.NewText(""),
	}
}

func complete(t *testing.T, store *core.EventStore) error {
	t.Helper()
	command := storetest.Must(Parse(session, theTurn, theCall, 0, "", ""))
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}
