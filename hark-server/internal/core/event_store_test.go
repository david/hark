package core

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/david/hark/hark-server/internal/harktest"
)

func TestAppendedEventIsReadBackByItsTagWithPositionAndTime(t *testing.T) {
	store := newStore(t)
	created := event("session-created.v1", "session:1")

	appendEvents(t, store, created)

	got, last, err := store.Read(t.Context(), Query{{Tags: []string{"session:1"}}}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	created.Position, created.RecordedAt = 1, "2026-01-01T00:00:00.000Z"
	if !reflect.DeepEqual(got, []StoredEvent{created}) || last != 1 {
		t.Errorf("got %+v at %d, want %+v at 1", got, last, created)
	}
}

func TestReadReturnsOnlyOneSessionsEventsInOrder(t *testing.T) {
	store := newStore(t)
	first := event("session-created.v1", "session:1")
	other := event("session-created.v1", "session:2")
	second := event("session-killed.v1", "session:1")
	appendEvents(t, store, first, other, second)

	assertEvents(t, store, lifecycleOf("session:1"), first, second)
}

func TestAppendIsRefusedWhenTheSessionChangedSinceTheRead(t *testing.T) {
	store := newStore(t)
	first := event("session-created.v1", "session:1")
	concurrent := event("session-created.v1", "session:1")
	appendEvents(t, store, first)
	byTypeAndTag := readCondition(t, store, lifecycleOf("session:1"))
	byTag := readCondition(t, store, Query{{Tags: []string{"session:1"}}})
	appendEvents(t, store, concurrent)

	for _, condition := range []Condition{byTypeAndTag, byTag} {
		_, err := store.Append(t.Context(), []StoredEvent{event("session-killed.v1", "session:1")}, condition)
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("got %v, want ErrConflict", err)
		}
	}
	assertEvents(t, store, lifecycleOf("session:1"), first, concurrent)
}

func TestAppendIsSavedWhenOnlyAnotherSessionChangedSinceTheRead(t *testing.T) {
	store := newStore(t)
	first := event("session-created.v1", "session:1")
	second := event("session-killed.v1", "session:1")
	appendEvents(t, store, first)
	condition := readCondition(t, store, lifecycleOf("session:1"))
	appendEvents(t, store, event("session-created.v1", "session:2"))

	if _, err := store.Append(t.Context(), []StoredEvent{second}, condition); err != nil {
		t.Fatal(err)
	}

	assertEvents(t, store, lifecycleOf("session:1"), first, second)
}

func TestNothingIsSavedWhenTheSecondOfTwoEventsIsInvalid(t *testing.T) {
	store := newStore(t)
	valid := event("session-created.v1", "session:1")
	invalid := event("session-killed.v1", "session:1")
	invalid.Data = []byte("{")

	if _, err := store.Append(t.Context(), []StoredEvent{valid, invalid}, Condition{}); err == nil {
		t.Fatal("append succeeded, want an error")
	}

	assertEvents(t, store, lifecycleOf("session:1"))
}

func TestReadReturnsEventsMatchingAnyQueryItemOnce(t *testing.T) {
	store := newStore(t)
	matchesBoth := event("session-created.v1", "session:1", "spawnedBy:9")
	matchesSecond := event("session-killed.v1", "session:2", "spawnedBy:9")
	wrongType := event("session-killed.v1", "session:1")
	missingTag := event("session-created.v1", "session:1")
	appendEvents(t, store, matchesBoth, matchesSecond, wrongType, missingTag)

	query := Query{
		{Types: []string{"session-created.v1"}, Tags: []string{"session:1", "spawnedBy:9"}},
		{Types: []string{"session-created.v1", "session-killed.v1"}, Tags: []string{"spawnedBy:9"}},
	}

	assertEvents(t, store, query, matchesBoth, matchesSecond)
}

func TestOnlyOneOfTwoConcurrentAppendsOnTheSameFactIsSaved(t *testing.T) {
	store := newStore(t)
	condition := readCondition(t, store, lifecycleOf("session:1"))

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = store.Append(t.Context(), []StoredEvent{event("session-created.v1", "session:1")}, condition)
		})
	}
	wg.Wait()

	conflicts := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, ErrConflict):
			conflicts++
		case err != nil:
			t.Fatal(err)
		}
	}
	if conflicts != 1 {
		t.Errorf("got %d conflicts, want 1", conflicts)
	}
}

func TestReadAfterAPositionWithALimit(t *testing.T) {
	store := newStore(t)
	appendEvents(t, store,
		event("session-created.v1", "session:1"),
		event("session-created.v1", "session:2"),
		event("session-created.v1", "session:3"),
	)

	got, last, err := store.Read(t.Context(), Query{{}}, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Tags[0] != "session:2" || last != 2 {
		t.Errorf("got %+v and last %d, want session:2 at 2", got, last)
	}
}

func newStore(t *testing.T) *EventStore {
	return NewEventStore(harktest.DB(t), harktest.Clock())
}

func event(eventType string, tags ...string) StoredEvent {
	return StoredEvent{Type: eventType, Tags: tags, Data: []byte(`{"key": "value"}`), Metadata: []byte(`{"actor": "test"}`)}
}

func lifecycleOf(session string) Query {
	return Query{{Types: []string{"session-created.v1", "session-killed.v1"}, Tags: []string{session}}}
}

func appendEvents(t *testing.T, store *EventStore, events ...StoredEvent) {
	t.Helper()
	for _, event := range events {
		if _, err := store.Append(t.Context(), []StoredEvent{event}, Condition{}); err != nil {
			t.Fatal(err)
		}
	}
}

func readCondition(t *testing.T, store *EventStore, query Query) Condition {
	t.Helper()
	_, last, err := store.Read(t.Context(), query, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return Condition{Query: query, After: last}
}

func assertEvents(t *testing.T, store *EventStore, query Query, want ...StoredEvent) {
	t.Helper()
	got, _, err := store.Read(t.Context(), query, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		got[i].Position, got[i].RecordedAt = 0, ""
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAppendReturnsThePositionOfItsLastEvent(t *testing.T) {
	store := newStore(t)
	appendEvents(t, store, event("session-created.v1", "session:1"))

	position, err := store.Append(t.Context(), []StoredEvent{event("session-created.v1", "session:2"), event("session-killed.v1", "session:2")}, Condition{})

	if err != nil || position != 3 {
		t.Errorf("got %d, %v; want 3", position, err)
	}
}

func TestAQueryItemEndsAtItsOwnPosition(t *testing.T) {
	store := newStore(t)
	one, two, three := event("session-created.v1", "session:1"), event("session-created.v1", "session:2"), event("session-killed.v1", "session:1")
	four := event("session-killed.v1", "session:2")
	appendEvents(t, store, one, two, three, four)

	assertEvents(t, store, Query{{Tags: []string{"session:1"}, Until: 2}, {Tags: []string{"session:2"}}}, one, two, four)
	assertEvents(t, store, Query{{Tags: []string{"session:1"}, Until: 3}}, one, three)
	assertEvents(t, store, Query{{Types: []string{"session-created.v1", "session-killed.v1"}, Until: 3}}, one, two, three)
}
