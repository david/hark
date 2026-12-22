package send_message

import (
	"errors"
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
	"hark/sessions"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	messageID = "00000000-0000-7000-8000-000000000002"
)

func TestAMessageToASessionIsRecordedFromItsSender(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	peer := storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-000000000009"))

	if err := send(t, store, peer.Actor(), "hi"); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	got := saved[len(saved)-1]
	want := `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","from":"session:00000000-0000-7000-8000-000000000009","text":"hi","images":[]}`
	if got.Type != "message-received.v1" || string(got.Data) != want || string(got.Metadata) != `{"actor":"session:00000000-0000-7000-8000-000000000009","client":"none"}` {
		t.Errorf("got %s %s %s", got.Type, got.Data, got.Metadata)
	}
}

func TestAMessageToAMissingSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)

	err := send(t, store, core.UserActor(), "hi")

	if !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
	storetest.AssertSaved(t, store)
}

func TestBlankTextIsRefusedAtParse(t *testing.T) {
	if _, err := Parse(storetest.Must(events.ParseSessionID(sessionID)), messageID, " \n", nil); err == nil {
		t.Error("Parse succeeded, want an error")
	}
}

func send(t *testing.T, store *core.EventStore, actor core.Actor, text string) error {
	t.Helper()
	command, err := Parse(storetest.Must(events.ParseSessionID(sessionID)), messageID, text, nil)
	if err != nil {
		t.Fatal(err)
	}
	return Handle(t.Context(), store, actor, core.NoClient(), command)
}

func TestAMessageToAKilledSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	id := storetest.Must(events.ParseSessionID(sessionID))
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.SessionKilled{SessionID: id})

	err := send(t, store, core.UserActor(), "hi")

	if !errors.As(err, &sessions.ErrKilled{}) || err.Error() != "session "+sessionID+" is killed" {
		t.Errorf("got %v, want ErrKilled", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-killed.v1")
}

func TestAMessageToAnArchivedSessionIsRefusedUntilItIsUnarchived(t *testing.T) {
	store := storetest.NewStore(t)
	id := storetest.Must(events.ParseSessionID(sessionID))
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.SessionArchived{SessionID: id})

	err := send(t, store, core.UserActor(), "hi")

	if !errors.As(err, &sessions.ErrArchived{}) || err.Error() != "session "+sessionID+" is archived" {
		t.Errorf("got %v, want ErrArchived", err)
	}
	storetest.Given(t, store, events.SessionUnarchived{SessionID: id})
	if err := send(t, store, core.UserActor(), "hi"); err != nil {
		t.Fatal(err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-archived.v1", "session-unarchived.v1", "message-received.v1")
}

func TestAMessageIDIsUsedOnce(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := send(t, store, core.UserActor(), "hi"); err != nil {
		t.Fatal(err)
	}

	err := send(t, store, core.UserActor(), "hi again")

	if !errors.Is(err, ErrMessageExists) {
		t.Errorf("got %v, want ErrMessageExists", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "message-received.v1")
}
