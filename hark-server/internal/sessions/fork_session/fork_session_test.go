package fork_session

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	originalID = "00000000-0000-7000-8000-000000000001"
	forkID     = "00000000-0000-7000-8000-000000000002"
	creatorID  = "00000000-0000-7000-8000-000000000003"
)

var (
	theOriginal = storetest.Must(events.ParseSessionID(originalID))
	theCreator  = storetest.Must(events.ParseSessionID(creatorID))
	message1    = storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
	message2    = storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000002"))
	turn1       = storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011"))
	turn2       = storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000012"))
	plan        = storetest.Must(events.ParseFilePath("/w/plan.md"))
	old, edited = events.HashOf([]byte("old")), events.HashOf([]byte("new"))
)

func command(creator events.Spawner) Command {
	return storetest.Must(Parse(forkID, theOriginal, "", creator))
}

func fork(t *testing.T, store *core.EventStore, creator events.Spawner) (events.ForkPoint, error) {
	t.Helper()
	return Handle(t.Context(), store, core.UserActor(), core.NoClient(), command(creator))
}

func loaded(hash events.FileHash) events.ContextLoaded {
	return events.ContextLoaded{
		SessionID: theOriginal,
		Files:     storetest.Must(events.NewLoadedFiles([]events.LoadedFile{{Path: plan, SHA256: hash}})),
		Skills:    events.NoSkillCatalog(),
	}
}

func turn(id events.TurnID, message events.MessageID) []core.Event {
	return storetest.Turn(theOriginal, id, message)
}

func TestAForkIsTheOriginalAgainUpToItsLastTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(originalID), loaded(old))
	storetest.Given(t, store, storetest.MessageReceived(theOriginal, message1, "hi"))
	storetest.Given(t, store, turn(turn1, message1)...)
	storetest.Given(t, store, storetest.SessionCreated(creatorID), storetest.MessageReceived(theOriginal, message2, "waits"))
	point, err := fork(t, store, events.SpawnedBy(theCreator))
	if err != nil {
		t.Fatal(err)
	}
	saved := storetest.Saved(t, store)
	i := slices.IndexFunc(saved, func(e core.StoredEvent) bool { return e.Type == "turn-ended.v1" })
	if point.Position() != saved[i].Position {
		t.Errorf("forked at %d, want the end of the turn at %d", point.Position(), saved[i].Position)
	}
	var got []string
	for _, e := range saved[len(saved)-3:] {
		got = append(got, e.Type+" "+string(e.Data))
	}
	want := []string{
		`session-created.v1 {"sessionId":"` + forkID + `","runtime":"scripted","model":"scripted","effort":"default","cwd":"/w","systemPrompt":"Use hark.","spawnedBy":"` + creatorID + `","forkedFrom":{"sessionId":"` + originalID + `","position":`,
		`subscribed.v1 {"sessionId":"` + forkID + `","subscriber":"` + creatorID + `","events":["turn-ended"]}`,
		`context-loaded.v1 {"sessionId":"` + forkID + `","files":[{"path":"/w/plan.md","sha256":"` + old.String() + `"}],`,
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("got %s\nwant %s", got[i], want[i])
		}
	}
}

func TestAForkHasAContextReplacedSinceTheLastTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(originalID), storetest.MessageReceived(theOriginal, message1, "hi"))
	storetest.Given(t, store, turn(turn1, message1)...)
	storetest.Given(t, store, storetest.ContextReplaced(theOriginal, 4, "SUMMARY"), storetest.MessageReceived(theOriginal, message2, "waits"))
	if point, err := fork(t, store, events.NoSpawner()); err != nil || point.Position() != 5 {
		t.Errorf("forked at %d, %v; want at the replacement, 5", point.Position(), err)
	}
}

func TestAForkHasLoadedWhatTheConversationHolds(t *testing.T) {
	first := []core.Event{storetest.SessionCreated(originalID), loaded(old), storetest.MessageReceived(theOriginal, message1, "hi")}
	started, ended := turn(turn2, message2)[:1], turn(turn2, message2)[1:]
	reload := []core.Event{loaded(edited)}
	received := []core.Event{storetest.MessageReceived(theOriginal, message2, "changed")}
	for name, tc := range map[string]struct {
		then []core.Event
		want events.FileHash
	}{
		"nothing since it was created":                {nil, old},
		"told with a turn's messages":                 {slices.Concat(turn(turn1, message1), received, reload, started, ended), edited},
		"reloaded during a turn":                      {slices.Concat(turn(turn1, message1), received, started, reload, ended), edited},
		"told with messages that wait":                {slices.Concat(turn(turn1, message1), received, reload), old},
		"told with messages that wait, never started": {slices.Concat(received, reload), old},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, first...)
			for _, e := range tc.then {
				storetest.Given(t, store, e)
			}
			if _, err := fork(t, store, events.NoSpawner()); err != nil {
				t.Fatal(err)
			}
			saved := storetest.Saved(t, store)
			last := storetest.Must(core.Decode[events.ContextLoaded](saved[len(saved)-1].Data))
			files, _ := last.Files.Files()
			if last.SessionID.String() != forkID || len(files) != 1 || files[0].SHA256 != tc.want {
				t.Errorf("the fork loaded %+v, want %s", files, tc.want)
			}
		})
	}
}

func TestAKilledOrArchivedSessionCannotFork(t *testing.T) {
	for name, gone := range map[string]core.Event{"killed": events.SessionKilled{SessionID: theCreator}, "archived": events.SessionArchived{SessionID: theCreator}} {
		store := storetest.NewStore(t)
		storetest.Given(t, store, storetest.SessionCreated(originalID))
		storetest.Given(t, store, storetest.SessionCreated(creatorID), gone)
		if _, err := fork(t, store, events.SpawnedBy(theCreator)); err == nil || err.Error() != "session "+creatorID+" is "+name {
			t.Errorf("got %v, want it refused as %s", err, name)
		}
	}
}

func TestATurnThatStartsBetweenReadAndAppendConflictsAndTheRetryRefuses(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(originalID), storetest.MessageReceived(theOriginal, message1, "hi"))
	var state facts
	err := core.Execute(t.Context(), store, core.UserActor(), core.NoClient(),
		func() ([]core.Event, error) {
			storetest.Given(t, store, turn(turn1, message1)[0])
			return Decide(core.UserActor(), command(events.NoSpawner()), state)
		},
		originalState(theOriginal, &state.original), statusOf(theOriginal, &state.status),
	)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}
	if _, err := fork(t, store, events.NoSpawner()); !errors.As(err, &ErrRunning{}) {
		t.Errorf("got %v, want ErrRunning", err)
	}
	if _, err := sessions.HistoryOf(t.Context(), store, storetest.Must(events.ParseSessionID(forkID))); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("the refused fork exists: %v", err)
	}
}
