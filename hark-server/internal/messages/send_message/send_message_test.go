package send_message

import (
	"errors"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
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

func TestAForkRefusesAnImageNumberItInheritedButNotOneThatWaitedAtTheFork(t *testing.T) {
	const forkID = "00000000-0000-7000-8000-000000000003"
	original, fork := storetest.Must(events.ParseSessionID(sessionID)), storetest.Must(events.ParseSessionID(forkID))
	png := []byte("\x89PNG\r\n\x1a\n")
	sendImage := func(store *core.EventStore, to events.SessionID, id string, number int) error {
		t.Helper()
		command, err := Parse(to, id, "look", []Upload{{Number: number, Data: png}})
		if err != nil {
			t.Fatal(err)
		}
		return Handle(t.Context(), store, core.UserActor(), core.NoClient(), command)
	}
	next := func(store *core.EventStore, id events.SessionID, want int) {
		t.Helper()
		if got, err := NextImage(t.Context(), store, id); err != nil || got != want {
			t.Errorf("the next image is %d, %v; want %d", got, err, want)
		}
	}
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if err := sendImage(store, original, messageID, 1); err != nil {
		t.Fatal(err)
	}
	storetest.Given(t, store, storetest.Turn(original, storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000011")), storetest.Must(events.ParseMessageID(messageID)))...)
	if err := sendImage(store, original, "00000000-0000-7000-8000-000000000012", 2); err != nil {
		t.Fatal(err)
	}
	storetest.Given(t, store, storetest.SessionForked(forkID, original, int64(len(storetest.Saved(t, store)))))

	next(store, fork, 2)
	var used ErrImageNumberUsed
	if err := sendImage(store, fork, "00000000-0000-7000-8000-000000000013", 1); !errors.As(err, &used) || used.Next != 2 {
		t.Errorf("got %v, want ErrImageNumberUsed with 2 next", err)
	}
	if err := sendImage(store, fork, "00000000-0000-7000-8000-000000000014", 2); err != nil {
		t.Error(err)
	}
	next(store, fork, 3)
	next(store, original, 3)
}
