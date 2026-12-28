package sessions_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

func testID(kind, n int) string {
	return fmt.Sprintf("00000000-0000-7000-8000-%06d%06d", kind, n)
}

func sessionN(n int) events.SessionID {
	return storetest.Must(events.ParseSessionID(testID(1, n)))
}

func messageN(n int) events.MessageID {
	return storetest.Must(events.ParseMessageID(testID(2, n)))
}

func turnN(n int) events.TurnID {
	return storetest.Must(events.ParseTurnID(testID(3, n)))
}

func say(session, message int) core.Event {
	return storetest.MessageReceived(sessionN(session), messageN(message), fmt.Sprintf("m%d", message))
}

// notice is a message that told the session of a changed file.
func notice(session, message int) []core.Event {
	return []core.Event{say(session, message), events.FileChangeSent{SessionID: sessionN(session), MessageID: messageN(message),
		Path: storetest.Must(events.ParseFilePath("/w/AGENTS.md")), Content: events.TextContent()}}
}

func head(t *testing.T, store *core.EventStore) int64 {
	saved := storetest.Saved(t, store)
	return saved[len(saved)-1].Position
}

func fork(t *testing.T, store *core.EventStore, from, to int) {
	t.Helper()
	storetest.Given(t, store, storetest.SessionForked(testID(1, to), sessionN(from), head(t, store)))
}

func historyOf(t *testing.T, store *core.EventStore, session int) sessions.History {
	t.Helper()
	history, err := sessions.HistoryOf(t.Context(), store, sessionN(session))
	if err != nil {
		t.Fatal(err)
	}
	return history
}

func texts(t *testing.T, store *core.EventStore, history sessions.History) []string {
	t.Helper()
	var texts []string
	err := history.Load(t.Context(), store, core.NewFact(&texts, nil,
		core.On(func(texts []string, e events.MessageReceived) []string { return append(texts, e.Text.String()) }),
	))
	if err != nil {
		t.Fatal(err)
	}
	return texts
}

func assertTexts(t *testing.T, store *core.EventStore, history sessions.History, want ...string) {
	t.Helper()
	if got := texts(t, store, history); !slices.Equal(got, want) {
		t.Errorf("got messages %q, want %q", got, want)
	}
}

func TestASessionThatIsNoForkHasItsOwnHistoryWithItsWaitingMessages(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(testID(1, 1)), storetest.SessionCreated(testID(1, 2)), say(1, 1), say(2, 2))
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(1), messageN(1))...)
	storetest.Given(t, store, say(1, 3))

	history := historyOf(t, store, 1)

	assertTexts(t, store, history, "m1", "m3")
	assertTexts(t, store, history.Inherited())
	want := core.Query{{Tags: []string{sessionN(1).Tag().String()}}}
	if got := history.Query(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := history.Inherited().Query(); got != nil {
		t.Errorf("got %+v, want no query", got)
	}
}

func TestAForksHistoryIsTheOriginalsUpToTheForkThenItsOwn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(testID(1, 1)), say(1, 1))
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(1), messageN(1))...)
	fork(t, store, 1, 2)
	storetest.Given(t, store, say(1, 2))
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(2), messageN(2))...)
	storetest.Given(t, store, say(2, 3))

	assertTexts(t, store, historyOf(t, store, 2), "m1", "m3")
	assertTexts(t, store, historyOf(t, store, 2).Inherited(), "m1")
	assertTexts(t, store, historyOf(t, store, 1), "m1", "m2")
}

func TestAMessageWaitingAtTheForkIsLeftOutWithTheEventsAboutIt(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(testID(1, 1)), say(1, 1))
	storetest.Given(t, store, notice(1, 2)...)
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(1), messageN(1), messageN(2))...)
	storetest.Given(t, store, say(1, 3))
	storetest.Given(t, store, notice(1, 4)...)
	fork(t, store, 1, 2)
	// The original takes them after the fork, which changes nothing for the fork.
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(2), messageN(3), messageN(4))...)
	storetest.Given(t, store, notice(2, 5)...)

	history, err := historyOf(t, store, 2).Read(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, event := range history {
		got = append(got, event.Type)
	}
	want := []string{
		"session-created.v1", "message-received.v1", "message-received.v1", "file-change-sent.v1", "turn-started.v1", "turn-ended.v1",
		"session-created.v1", "message-received.v1", "file-change-sent.v1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	assertTexts(t, store, historyOf(t, store, 2), "m1", "m2", "m5")
	assertTexts(t, store, historyOf(t, store, 1), "m1", "m2", "m3", "m4")
}

func TestAForkOfAForkInheritsFromEachUpToItsOwnForkPoint(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(testID(1, 1)), say(1, 1))
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(1), messageN(1))...)
	storetest.Given(t, store, say(1, 2))
	fork(t, store, 1, 2)
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(2), messageN(2))...)
	storetest.Given(t, store, say(2, 3))
	storetest.Given(t, store, storetest.Turn(sessionN(2), turnN(3), messageN(3))...)
	storetest.Given(t, store, say(2, 4))
	fork(t, store, 2, 3)
	storetest.Given(t, store, storetest.Turn(sessionN(2), turnN(4), messageN(4))...)
	storetest.Given(t, store, say(1, 5), say(2, 6), say(3, 7))

	assertTexts(t, store, historyOf(t, store, 3), "m1", "m3", "m7")
	assertTexts(t, store, historyOf(t, store, 3).Inherited(), "m1", "m3")
	assertTexts(t, store, historyOf(t, store, 2), "m1", "m3", "m4", "m6")
}

func TestAForkOfAnUnusedForkInheritsTheOriginalsHistory(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(testID(1, 1)), say(1, 1))
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(1), messageN(1))...)
	storetest.Given(t, store, say(1, 2))
	fork(t, store, 1, 2)
	storetest.Given(t, store, storetest.Turn(sessionN(1), turnN(2), messageN(2))...)
	fork(t, store, 2, 3)

	assertTexts(t, store, historyOf(t, store, 3), "m1")
}

func TestASessionThatDoesNotExistHasNoHistory(t *testing.T) {
	_, err := sessions.HistoryOf(t.Context(), storetest.NewStore(t), sessionN(1))
	if !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}
