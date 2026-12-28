package create_session

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

func TestCreatingASessionSavesItByTheUser(t *testing.T) {
	store := storetest.NewStore(t)

	if err := create(t, store, "/w"); err != nil {
		t.Fatal(err)
	}

	storetest.AssertSaved(t, store, sessionCreated(), contextLoaded(2))
}

func TestCreatingAnExistingSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	if err := create(t, store, "/w"); err != nil {
		t.Fatal(err)
	}

	if err := create(t, store, "/w"); !errors.Is(err, ErrSessionExists) {
		t.Errorf("got %v, want ErrSessionExists", err)
	}

	storetest.AssertSaved(t, store, sessionCreated(), contextLoaded(2))
}

func TestMalformedPropertiesAreRefusedAtParse(t *testing.T) {
	for _, args := range [][5]string{
		{sessionID, "scripted", "scripted", "w", "Use hark."},
		{sessionID, "scripted", " ", "/w", "Use hark."},
		{sessionID, "scripted", "scripted", "/w", " \n"},
		{"x", "scripted", "scripted", "/w", "Use hark."},
		{sessionID, "Scripted", "scripted", "/w", "Use hark."},
	} {
		if _, err := Parse(args[0], args[1], args[2], "default", args[3], args[4], "", "", events.NoSpawner(), false, nil, nil); err == nil {
			t.Errorf("Parse%q succeeded, want an error", args)
		}
	}
}

func create(t *testing.T, store *core.EventStore, cwd string) error {
	t.Helper()
	command, err := Parse(sessionID, "scripted", "scripted", "default", cwd, "Use hark.", "", "", events.NoSpawner(), false, nil, nil)
	if err != nil {
		return err
	}
	return Handle(t.Context(), store, core.UserActor(), core.NoClient(), command)
}

func TestASessionCreatedByASessionIsItsChild(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(spawnerID))

	if err := spawn(t, store); err != nil {
		t.Fatal(err)
	}

	got := storetest.Saved(t, store)[1]
	if want := []string{"session:" + sessionID, "spawnedBy:" + spawnerID}; !reflect.DeepEqual(got.Tags, want) {
		t.Errorf("got tags %q, want %q", got.Tags, want)
	}
	if !strings.Contains(string(got.Data), `"spawnedBy":"`+spawnerID+`"`) || string(got.Metadata) != `{"actor":"session:`+spawnerID+`","client":"none"}` {
		t.Errorf("got %s %s", got.Data, got.Metadata)
	}
}

func TestAKilledSessionCannotSpawn(t *testing.T) {
	store := storetest.NewStore(t)
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	storetest.Given(t, store, storetest.SessionCreated(spawnerID), events.SessionKilled{SessionID: spawner})

	err := spawn(t, store)

	if !errors.As(err, &sessions.ErrKilled{}) || err.Error() != "session "+spawnerID+" is killed" {
		t.Errorf("got %v, want ErrKilled", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-killed.v1")
}

func TestAnArchivedSessionCannotSpawn(t *testing.T) {
	store := storetest.NewStore(t)
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	storetest.Given(t, store, storetest.SessionCreated(spawnerID), events.SessionArchived{SessionID: spawner})

	err := spawn(t, store)

	if !errors.As(err, &sessions.ErrArchived{}) || err.Error() != "session "+spawnerID+" is archived" {
		t.Errorf("got %v, want ErrArchived", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-archived.v1")
}

func TestAKillOfTheSpawnerBetweenReadAndAppendConflictsAndTheRetryRefuses(t *testing.T) {
	store := storetest.NewStore(t)
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	storetest.Given(t, store, storetest.SessionCreated(spawnerID))
	command := spawnCommand(t)
	var state facts

	err := core.Execute(t.Context(), store, spawner.Actor(), core.NoClient(),
		func() ([]core.Event, error) {
			storetest.Given(t, store, events.SessionKilled{SessionID: spawner})
			return Decide(spawner.Actor(), command, state)
		},
		sessionExists(command.sessionID, &state.exists), creatorStatus(spawner, &state.creator),
	)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}

	if err := spawn(t, store); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-killed.v1")
}

func TestASessionCreatedWithNoParentHasNoSpawnerButItsCreatorIsTheActor(t *testing.T) {
	store := storetest.NewStore(t)
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	storetest.Given(t, store, storetest.SessionCreated(spawnerID))

	if err := Handle(t.Context(), store, spawner.Actor(), core.NoClient(), createdBySpawner(t, true)); err != nil {
		t.Fatal(err)
	}

	got := storetest.Saved(t, store)[1]
	if want := []string{"session:" + sessionID}; !reflect.DeepEqual(got.Tags, want) {
		t.Errorf("got tags %q, want %q", got.Tags, want)
	}
	if !strings.Contains(string(got.Data), `"spawnedBy":"none"`) || string(got.Metadata) != `{"actor":"session:`+spawnerID+`","client":"none"}` {
		t.Errorf("got %s %s", got.Data, got.Metadata)
	}
}

func TestAKilledSessionCannotCreateASessionWithNoParent(t *testing.T) {
	store := storetest.NewStore(t)
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	storetest.Given(t, store, storetest.SessionCreated(spawnerID), events.SessionKilled{SessionID: spawner})

	err := Handle(t.Context(), store, spawner.Actor(), core.NoClient(), createdBySpawner(t, true))

	if !errors.As(err, &sessions.ErrKilled{}) || err.Error() != "session "+spawnerID+" is killed" {
		t.Errorf("got %v, want ErrKilled", err)
	}
	storetest.AssertSavedTypes(t, store, "session-created.v1", "session-killed.v1")
}

const spawnerID = "00000000-0000-7000-8000-000000000009"

func spawnCommand(t *testing.T) Command {
	t.Helper()
	return createdBySpawner(t, false)
}

func createdBySpawner(t *testing.T, noParent bool) Command {
	t.Helper()
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	command, err := Parse(sessionID, "scripted", "scripted", "default", "/w", "Use hark.", "", "Review PR 123", events.SpawnedBy(spawner), noParent, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func spawn(t *testing.T, store *core.EventStore) error {
	t.Helper()
	spawner := storetest.Must(events.ParseSessionID(spawnerID))
	return Handle(t.Context(), store, spawner.Actor(), core.NoClient(), spawnCommand(t))
}

func sessionCreated() core.StoredEvent {
	return core.StoredEvent{
		Position:   1,
		Type:       "session-created.v1",
		Tags:       []string{"session:" + sessionID},
		Data:       []byte(`{"sessionId":"` + sessionID + `","runtime":"scripted","model":"scripted","effort":"default","cwd":"/w","systemPrompt":"Use hark.","spawnedBy":"none","forkedFrom":"none"}`),
		Metadata:   []byte(`{"actor":"user","client":"none"}`),
		RecordedAt: "2026-01-01T00:00:00.000Z",
	}
}

func contextLoaded(position int64) core.StoredEvent {
	return core.StoredEvent{
		Position:   position,
		Type:       "context-loaded.v1",
		Tags:       []string{"session:" + sessionID},
		Data:       []byte(`{"sessionId":"` + sessionID + `","files":[],"skills":[]}`),
		Metadata:   []byte(`{"actor":"user","client":"none"}`),
		RecordedAt: "2026-01-01T00:00:00.000Z",
	}
}

func TestASpawnerSubscribesToEveryTurnEndOfItsChild(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(spawnerID))

	if err := spawn(t, store); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	got := saved[len(saved)-2]
	want := `{"sessionId":"` + sessionID + `","subscriber":"` + spawnerID + `","events":["turn-ended"]}`
	if got.Type != "subscribed.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want subscribed.v1 %s", got.Type, got.Data, want)
	}
}

func TestASessionWithNoSpawnerSubscribesNothing(t *testing.T) {
	spawner := events.SpawnedBy(storetest.Must(events.ParseSessionID(spawnerID)))
	for _, c := range []struct {
		spawner  events.Spawner
		noParent bool
	}{{spawner, true}, {events.NoSpawner(), false}} {
		command, err := Parse(sessionID, "scripted", "scripted", "default", "/w", "Use hark.", "", "Review PR 123", c.spawner, c.noParent, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if events, _ := Decide(core.UserActor(), command, facts{}); len(events) != 3 {
			t.Errorf("%+v: got %d events, want only session-created, session-titled and context-loaded", c, len(events))
		}
	}
}

func TestASessionRecordsTheFilesAndSkillsItLoadedWithItsCreation(t *testing.T) {
	store := storetest.NewStore(t)
	hash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	files := []events.LoadedFile{{
		Path:   storetest.Must(events.ParseFilePath("/w/AGENTS.md")),
		SHA256: storetest.Must(events.ParseFileHash(hash)),
	}}
	skills := []events.CatalogedSkill{{
		Name:        storetest.Must(events.ParseSkillName("review")),
		Description: storetest.Must(events.ParseSkillDescription("Review code.")),
		Path:        storetest.Must(events.ParseFilePath("/w/.agents/skills/review/SKILL.md")),
		SHA256:      storetest.Must(events.ParseFileHash(hash)),
	}}
	command := storetest.Must(Parse(sessionID, "scripted", "scripted", "default", "/w", "Use hark.", "", "", events.NoSpawner(), false, files, skills))

	if err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), command); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	got := saved[len(saved)-1]
	want := `{"sessionId":"` + sessionID + `","files":[{"path":"/w/AGENTS.md","sha256":"` + hash + `"}],"skills":[{"name":"review","description":"Review code.","path":"/w/.agents/skills/review/SKILL.md","sha256":"` + hash + `"}]}`
	if len(saved) != 2 || got.Type != "context-loaded.v1" || string(got.Data) != want || got.RecordedAt != saved[0].RecordedAt {
		t.Errorf("got %d events, last %s %s, want context-loaded.v1 %s", len(saved), got.Type, got.Data, want)
	}
}

func TestASessionThatLoadedNothingRecordsEmptyLists(t *testing.T) {
	store := storetest.NewStore(t)
	if err := create(t, store, "/w"); err != nil {
		t.Fatal(err)
	}
	storetest.AssertSaved(t, store, sessionCreated(), contextLoaded(2))
}

func TestASessionCreatesUntitledSessionsWithoutATitleEvent(t *testing.T) {
	spawner := events.SpawnedBy(storetest.Must(events.ParseSessionID(spawnerID)))
	for _, noParent := range []bool{false, true} {
		store := storetest.NewStore(t)
		storetest.Given(t, store, storetest.SessionCreated(spawnerID))
		command := storetest.Must(Parse(sessionID, "scripted", "scripted", "default", "/w", "Use hark.", "", "", spawner, noParent, nil, nil))

		err := Handle(t.Context(), store, storetest.Must(events.ParseSessionID(spawnerID)).Actor(), core.NoClient(), command)

		if err != nil {
			t.Fatalf("noParent %v: %v", noParent, err)
		}
		for _, e := range storetest.Saved(t, store) {
			if e.Type == "session-titled.v1" {
				t.Errorf("noParent %v: recorded %s", noParent, e.Data)
			}
		}
	}
}

func TestAGivenTitleIsRecordedAsChosen(t *testing.T) {
	store := storetest.NewStore(t)
	if err := spawnWith(t, store); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	got := saved[2]
	want := `{"sessionId":"` + sessionID + `","title":"Review PR 123"}`
	if got.Type != "session-titled.v1" || string(got.Data) != want || string(got.Metadata) != `{"actor":"session:`+spawnerID+`","client":"none"}` {
		t.Errorf("got %s %s %s, want session-titled.v1 %s", got.Type, got.Data, got.Metadata, want)
	}
}

func TestATitleIsParsed(t *testing.T) {
	if _, err := Parse(sessionID, "scripted", "scripted", "default", "/w", "Use hark.", "", "two\nlines", events.NoSpawner(), false, nil, nil); err == nil {
		t.Error("a title of two lines was accepted")
	}
}

func spawnWith(t *testing.T, store *core.EventStore) error {
	t.Helper()
	storetest.Given(t, store, storetest.SessionCreated(spawnerID))
	return spawn(t, store)
}
