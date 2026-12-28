package kill_session

import (
	"errors"
	"reflect"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	parent    = sessionID
	child     = "00000000-0000-7000-8000-000000000002"
	sibling   = "00000000-0000-7000-8000-000000000003"
	grandkid  = "00000000-0000-7000-8000-000000000004"
	latecomer = "00000000-0000-7000-8000-000000000005"
)

func TestKillingASessionRecordsItOnceByTheKiller(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))

	assertKilled(t, store, sessionID, sessionID)
	assertKilled(t, store, sessionID)

	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-killed.v1")
	if got := string(storetest.Saved(t, store)[1].Metadata); got != `{"actor":"user","client":"none"}` {
		t.Errorf("got metadata %s", got)
	}
}

func TestKillingAMissingSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	if _, err := kill(t, store, sessionID); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestKillingASessionKillsTheSessionsItSpawnedInOneAppendByTheKiller(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)

	assertKilled(t, store, parent, parent, child, sibling, grandkid)

	saved := storetest.Saved(t, store)[4:]
	for _, e := range saved {
		if e.Type != "session-killed.v1" || string(e.Metadata) != `{"actor":"user","client":"none"}` || e.RecordedAt != saved[0].RecordedAt {
			t.Errorf("got %s %s %s", e.Type, e.Metadata, e.RecordedAt)
		}
	}
}

func TestKillingAChildKillsItsSubtreeOnly(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)

	assertKilled(t, store, child, child, grandkid)
}

func TestAKilledChildIsNotKilledAgain(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	storetest.Given(t, store, events.SessionKilled{SessionID: id(child)})

	assertKilled(t, store, parent, parent, sibling, grandkid)

	killedChild := 0
	for _, e := range storetest.Saved(t, store) {
		if e.Type == "session-killed.v1" && reflect.DeepEqual(e.Tags, []string{"session:" + child}) {
			killedChild++
		}
	}
	if killedChild != 1 {
		t.Errorf("the child has %d session-killed events, want 1", killedChild)
	}
}

func TestAChildSpawnedBetweenReadAndAppendConflictsAndTheRetryKillsIt(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	ids, err := sessions.Tree(t.Context(), store, id(parent))
	if err != nil {
		t.Fatal(err)
	}
	tree := newTree(ids)

	err = core.Execute(t.Context(), store, core.UserActor(), core.NoClient(),
		func() ([]core.Event, error) {
			storetest.Given(t, store, spawned(latecomer, child))
			return Decide(core.UserActor(), Parse(id(parent)), tree)
		},
		nodeFacts(tree)...,
	)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}

	assertKilled(t, store, parent, parent, child, sibling, grandkid, latecomer)
}

func TestAChildMissingFromTheTreeMakesTheKillReadItAgain(t *testing.T) {
	tree := []node{{id: id(parent), state: state{exists: true}, children: []events.SessionID{id(child)}}}

	if _, err := Decide(core.UserActor(), Parse(id(parent)), tree); !errors.Is(err, errTreeChanged) {
		t.Errorf("got %v, want errTreeChanged", err)
	}
}

func givenTree(t *testing.T, store *core.EventStore) {
	t.Helper()
	storetest.Given(t, store,
		storetest.SessionCreated(parent),
		spawned(child, parent),
		spawned(sibling, parent),
		spawned(grandkid, child),
	)
}

func spawned(session, spawner string) events.SessionCreated {
	created := storetest.SessionCreated(session)
	created.SpawnedBy = events.SpawnedBy(id(spawner))
	return created
}

func id(raw string) events.SessionID {
	return storetest.Must(events.ParseSessionID(raw))
}

func assertKilled(t *testing.T, store *core.EventStore, session string, want ...string) {
	t.Helper()
	killed, err := kill(t, store, session)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, k := range killed {
		got = append(got, k.String())
	}
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("killed %q, want %q", got, want)
	}
}

func kill(t *testing.T, store *core.EventStore, session string) ([]events.SessionID, error) {
	t.Helper()
	return Handle(t.Context(), store, core.UserActor(), core.NoClient(), Parse(id(session)))
}
