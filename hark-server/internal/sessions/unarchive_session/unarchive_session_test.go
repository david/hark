package unarchive_session

import (
	"errors"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	parent = "00000000-0000-7000-8000-000000000001"
	child  = "00000000-0000-7000-8000-000000000002"
)

func TestUnarchivingBringsBackTheNamedSessionOnly(t *testing.T) {
	store := storetest.NewStore(t)
	created := storetest.SessionCreated(child)
	created.SpawnedBy = events.SpawnedBy(id(parent))
	storetest.Given(t, store, storetest.SessionCreated(parent), created,
		events.SessionArchived{SessionID: id(parent)}, events.SessionArchived{SessionID: id(child)})

	if err := unarchive(t, store, parent); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	last := saved[len(saved)-1]
	if last.Type != "session-unarchived.v1" || string(last.Data) != `{"sessionId":"`+parent+`"}` || string(last.Metadata) != `{"actor":"user","client":"none"}` {
		t.Errorf("got %s %s %s", last.Type, last.Data, last.Metadata)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-created.v1", "session-archived.v1", "session-archived.v1", "session-unarchived.v1")
}

func TestUnarchivingASessionThatIsNotArchivedChangesNothing(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(parent),
		events.SessionArchived{SessionID: id(parent)}, events.SessionUnarchived{SessionID: id(parent)})

	if err := unarchive(t, store, parent); err != nil {
		t.Fatal(err)
	}

	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-archived.v1", "session-unarchived.v1")
}

func TestUnarchivingAMissingSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	if err := unarchive(t, store, parent); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func id(raw string) events.SessionID {
	return storetest.Must(events.ParseSessionID(raw))
}

func unarchive(t *testing.T, store *core.EventStore, session string) error {
	t.Helper()
	return Handle(t.Context(), store, core.UserActor(), core.NoClient(), Parse(id(session)))
}
