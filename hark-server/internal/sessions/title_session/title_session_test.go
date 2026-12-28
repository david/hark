package title_session

import (
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

func TestTitlingRecordsAChosenTitleByItsSetter(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	id := storetest.Must(events.ParseSessionID(sessionID))
	client := storetest.Must(core.ParseClientLabel("hark-titler"))

	if err := Handle(t.Context(), store, core.UserActor(), client, storetest.Must(Parse(id, "New name"))); err != nil {
		t.Fatal(err)
	}

	got := storetest.Saved(t, store)[1]
	if got.Type != "session-titled.v1" || string(got.Data) != `{"sessionId":"`+sessionID+`","title":"New name"}` || string(got.Metadata) != `{"actor":"user","client":"hark-titler"}` {
		t.Errorf("got %s %s %s", got.Type, got.Data, got.Metadata)
	}
}

func TestTitlingAnUnknownSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	id := storetest.Must(events.ParseSessionID(sessionID))

	err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), storetest.Must(Parse(id, "New name")))

	if _, ok := err.(sessions.ErrNotFound); !ok {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestABadTitleIsRefusedAtParse(t *testing.T) {
	id := storetest.Must(events.ParseSessionID(sessionID))
	for _, bad := range []string{"", "  ", "one\ntwo"} {
		if _, err := Parse(id, bad); err == nil {
			t.Errorf("Parse(%q) succeeded", bad)
		}
	}
}
