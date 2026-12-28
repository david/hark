package archive_session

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
	parent    = "00000000-0000-7000-8000-000000000001"
	child     = "00000000-0000-7000-8000-000000000002"
	sibling   = "00000000-0000-7000-8000-000000000003"
	grandkid  = "00000000-0000-7000-8000-000000000004"
	latecomer = "00000000-0000-7000-8000-000000000005"
	message   = "00000000-0000-7000-8000-000000000101"
	turn      = "00000000-0000-7000-8000-000000000201"
)

func TestArchivingASessionArchivesItsTreeRootFirstInOneAppendByTheArchiver(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)

	assertArchived(t, store, parent, parent, child, sibling, grandkid)

	saved := storetest.Saved(t, store)[4:]
	for _, e := range saved {
		if e.Type != "session-archived.v1" || string(e.Metadata) != `{"actor":"user","client":"none"}` || e.RecordedAt != saved[0].RecordedAt {
			t.Errorf("got %s %s %s", e.Type, e.Metadata, e.RecordedAt)
		}
	}
	assertArchived(t, store, parent)
}

func TestArchivingAChildArchivesItsSubtreeOnly(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)

	assertArchived(t, store, child, child, grandkid)
}

func TestArchivingAMissingSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	if _, err := archive(t, store, parent); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestARunningDescendantRefusesTheWholeArchive(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	storetest.Given(t, store, received(grandkid), started(grandkid))

	_, err := archive(t, store, parent)
	if !errors.As(err, &ErrRunning{}) || err.Error() != "session "+grandkid+" is running; interrupt it first, or kill it" {
		t.Errorf("got %v, want ErrRunning naming the grandkid", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-created.v1", "session-created.v1", "session-created.v1", "message-received.v1", "turn-started.v1")
}

func TestASessionWithMessagesWaitingRefusesTheArchive(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	storetest.Given(t, store, received(child))

	if _, err := archive(t, store, parent); !errors.As(err, &ErrPending{}) {
		t.Errorf("got %v, want ErrPending", err)
	}
}

func TestASessionWhoseTurnEndedCanBeArchived(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	storetest.Given(t, store, received(child), started(child), storetest.TurnEnded(id(child), storetest.Must(events.ParseTurnID(turn))))

	assertArchived(t, store, parent, parent, child, sibling, grandkid)
}

func TestAKilledSessionIsArchivedWhateverItWasDoing(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	storetest.Given(t, store, received(child), started(child), received(child), events.SessionKilled{SessionID: id(child)})

	assertArchived(t, store, parent, parent, child, sibling, grandkid)
}

func TestAnArchivedChildIsNotArchivedAgain(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	assertArchived(t, store, child, child, grandkid)

	assertArchived(t, store, parent, parent, sibling)
}

func TestATurnStartedBetweenReadAndAppendConflictsAndTheRetryRefuses(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	ids, err := sessions.Tree(t.Context(), store, id(parent))
	if err != nil {
		t.Fatal(err)
	}
	tree := newTree(ids)

	err = core.Execute(t.Context(), store, core.UserActor(), core.NoClient(),
		func() ([]core.Event, error) {
			storetest.Given(t, store, received(sibling), started(sibling))
			return Decide(core.UserActor(), Parse(id(parent)), tree)
		},
		nodeFacts(tree)...,
	)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}

	if _, err := archive(t, store, parent); !errors.As(err, &ErrRunning{}) {
		t.Errorf("got %v, want ErrRunning", err)
	}
}

func TestAChildSpawnedBetweenReadAndAppendConflictsAndTheRetryArchivesIt(t *testing.T) {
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

	assertArchived(t, store, parent, parent, child, sibling, grandkid, latecomer)
}

func TestASessionArchivingItselfIsNotRefusedForItsOwnTurn(t *testing.T) {
	store := storetest.NewStore(t)
	givenTree(t, store)
	storetest.Given(t, store, received(parent), started(parent))

	archived, err := archiveAs(t, store, id(parent).Actor(), parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 4 || archived[0] != id(parent) {
		t.Errorf("archived %v, want the whole tree, the parent first", archived)
	}
	saved := storetest.Saved(t, store)
	if e := saved[len(saved)-1]; string(e.Metadata) != `{"actor":"session:`+parent+`","client":"none"}` {
		t.Errorf("got metadata %s, want the session as the actor", e.Metadata)
	}
}

func TestASessionArchivingItselfIsStillRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		given   []core.Event
		actor   core.Actor
		session string
		want    error
	}{
		"by a running child":                        {[]core.Event{received(parent), started(parent), received(child), started(child)}, id(parent).Actor(), parent, ErrRunning{id(child)}},
		"by messages waiting for its next turn":     {[]core.Event{received(parent), started(parent), received(parent)}, id(parent).Actor(), parent, ErrPending{id(parent)}},
		"when another session archives it":          {[]core.Event{received(parent), started(parent)}, id(sibling).Actor(), parent, ErrRunning{id(parent)}},
		"when the user archives it":                 {[]core.Event{received(parent), started(parent)}, core.UserActor(), parent, ErrRunning{id(parent)}},
		"when a running child archives its spawner": {[]core.Event{received(child), started(child)}, id(child).Actor(), parent, ErrRunning{id(child)}},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			givenTree(t, store)
			storetest.Given(t, store, tc.given...)
			before := len(storetest.Saved(t, store))

			if _, err := archiveAs(t, store, tc.actor, tc.session); err != tc.want {
				t.Errorf("got %v, want %v", err, tc.want)
			}
			if after := len(storetest.Saved(t, store)); after != before {
				t.Errorf("saved %d events, want none", after-before)
			}
		})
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

func received(session string) events.MessageReceived {
	return events.MessageReceived{
		SessionID: id(session),
		MessageID: storetest.Must(events.ParseMessageID(message)),
		From:      storetest.Must(events.ParseSender("user")),
		Text:      storetest.Must(events.ParseMessageText("hi")),
		Images:    events.NoImages(),
	}
}

func started(session string) events.TurnStarted {
	return events.TurnStarted{
		SessionID:  id(session),
		TurnID:     storetest.Must(events.ParseTurnID(turn)),
		MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{storetest.Must(events.ParseMessageID(message))})),
	}
}

func id(raw string) events.SessionID {
	return storetest.Must(events.ParseSessionID(raw))
}

func assertArchived(t *testing.T, store *core.EventStore, session string, want ...string) {
	t.Helper()
	archived, err := archive(t, store, session)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, a := range archived {
		got = append(got, a.String())
	}
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("archived %q, want %q", got, want)
	}
}

func archive(t *testing.T, store *core.EventStore, session string) ([]events.SessionID, error) {
	t.Helper()
	return archiveAs(t, store, core.UserActor(), session)
}

func archiveAs(t *testing.T, store *core.EventStore, actor core.Actor, session string) ([]events.SessionID, error) {
	t.Helper()
	return Handle(t.Context(), store, actor, core.NoClient(), Parse(id(session)))
}
