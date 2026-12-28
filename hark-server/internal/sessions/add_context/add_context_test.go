package add_context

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
	theSession = storetest.Must(events.ParseSessionID(sessionID))
	file       = events.LoadedFile{
		Path:   storetest.Must(events.ParseFilePath("/w/plan.md")),
		SHA256: events.HashOf([]byte("Plan.\n")),
	}
)

func TestAnAddedFileIsRecordedWithoutTouchingTheCatalog(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))

	if err := Handle(t.Context(), store, theSession.Actor(), core.NoClient(), Parse(theSession, file)); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	got := saved[len(saved)-1]
	want := `{"sessionId":"` + sessionID + `","files":[{"path":"/w/plan.md","sha256":"` + file.SHA256.String() + `"}],"skills":"none"}`
	if got.Type != "context-loaded.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want context-loaded.v1 %s", got.Type, got.Data, want)
	}
}

func TestAMissingOrKilledSessionAddsNothing(t *testing.T) {
	store := storetest.NewStore(t)
	if err := Handle(t.Context(), store, theSession.Actor(), core.NoClient(), Parse(theSession, file)); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.SessionKilled{SessionID: theSession})
	if err := Handle(t.Context(), store, theSession.Actor(), core.NoClient(), Parse(theSession, file)); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-killed.v1")
}
