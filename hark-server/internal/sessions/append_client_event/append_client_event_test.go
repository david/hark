package append_client_event

import (
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

func TestAClientEventIsAppendedToAKilledSessionByItsCaller(t *testing.T) {
	store := storetest.NewStore(t)
	id := storetest.Must(events.ParseSessionID(sessionID))
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.SessionKilled{SessionID: id})
	client := storetest.Must(core.ParseClientLabel("hark-recap"))

	position, err := Handle(t.Context(), store, core.UserActor(), client, storetest.Must(Parse(id, "client:note", []byte(`{"a": 1}`))))

	if err != nil || position != 3 {
		t.Fatalf("got %d, %v; want 3", position, err)
	}
	got := storetest.Saved(t, store)[2]
	if got.Type != "client:note" || len(got.Tags) != 1 || got.Tags[0] != "session:"+sessionID || string(got.Data) != `{"sessionId":"`+sessionID+`","payload":{"a":1}}` || string(got.Metadata) != `{"actor":"user","client":"hark-recap"}` {
		t.Errorf("got %s %v %s %s", got.Type, got.Tags, got.Data, got.Metadata)
	}
}

func TestAppendingToAnUnknownSessionRecordsNothing(t *testing.T) {
	store := storetest.NewStore(t)
	id := storetest.Must(events.ParseSessionID(sessionID))

	_, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), storetest.Must(Parse(id, "client:note", []byte(`{}`))))

	if _, ok := err.(sessions.ErrNotFound); !ok {
		t.Errorf("got %v, want ErrNotFound", err)
	}
	storetest.AssertSavedTypes(t, store)
}

func TestABadTypeOrPayloadIsRefusedAtParse(t *testing.T) {
	id := storetest.Must(events.ParseSessionID(sessionID))
	for _, bad := range []struct{ eventType, payload string }{{"note", `{}`}, {"session-created.v1", `{}`}, {"client:note", `[1]`}, {"client:note", `nope`}} {
		if _, err := Parse(id, bad.eventType, []byte(bad.payload)); err == nil {
			t.Errorf("Parse(%q, %q) succeeded", bad.eventType, bad.payload)
		}
	}
}
