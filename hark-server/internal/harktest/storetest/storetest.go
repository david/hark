package storetest

import (
	"reflect"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/harktest"
)

func NewStore(t *testing.T) *core.EventStore {
	t.Helper()
	return core.NewEventStore(harktest.DB(t), harktest.Clock())
}

func Given(t *testing.T, store *core.EventStore, events ...core.Event) {
	t.Helper()
	err := core.Execute(t.Context(), store, core.SystemActor(), core.NoClient(), func() ([]core.Event, error) { return events, nil })
	if err != nil {
		t.Fatal(err)
	}
}

func Saved(t *testing.T, store *core.EventStore) []core.StoredEvent {
	t.Helper()
	got, _, err := store.Read(t.Context(), core.Query{{}}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func AssertSaved(t *testing.T, store *core.EventStore, want ...core.StoredEvent) {
	t.Helper()
	if got := Saved(t, store); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func AssertSavedTypes(t *testing.T, store *core.EventStore, want ...string) {
	t.Helper()
	var got []string
	for _, event := range Saved(t, store) {
		got = append(got, event.Type)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
