package unsubscribe_session

import (
	"errors"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
	"github.com/david/hark/hark-server/internal/sessions/subscribe_session"
)

const (
	a = "00000000-0000-7000-8000-00000000000a"
	b = "00000000-0000-7000-8000-00000000000b"
)

func id(raw string) events.SessionID {
	return storetest.Must(events.ParseSessionID(raw))
}

func unsubscribe(t *testing.T, store *core.EventStore, subscriber, session string) (bool, error) {
	t.Helper()
	command := storetest.Must(Parse(id(session), events.SpawnedBy(id(subscriber))))
	return Handle(t.Context(), store, id(subscriber).Actor(), core.NoClient(), command)
}

func TestUnsubscribingEndsTheSubscriptionOnce(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(a), storetest.SessionCreated(b),
		events.Subscribed{SessionID: id(b), Subscriber: id(a), Events: events.DefaultSubscribedEvents()})

	if done, err := unsubscribe(t, store, a, b); err != nil || !done {
		t.Fatalf("got %v %v, want true", done, err)
	}
	saved := storetest.Saved(t, store)
	got := saved[len(saved)-1]
	if want := `{"sessionId":"` + b + `","subscriber":"` + a + `"}`; got.Type != "unsubscribed.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want unsubscribed.v1 %s", got.Type, got.Data, want)
	}
	if done, err := unsubscribe(t, store, a, b); err != nil || done {
		t.Errorf("again: got %v %v, want false", done, err)
	}
	if n := len(storetest.Saved(t, store)); n != len(saved) {
		t.Errorf("again recorded %d events", n-len(saved))
	}
}

func TestUnsubscribingNeedsASessionAndAnExistingOne(t *testing.T) {
	if _, err := Parse(id(b), events.NoSpawner()); !errors.Is(err, subscribe_session.ErrNoSubscriber) {
		t.Errorf("got %v, want ErrNoSubscriber", err)
	}
	store := storetest.NewStore(t)
	if _, err := unsubscribe(t, store, a, b); !errors.As(err, new(sessions.ErrNotFound)) {
		t.Errorf("got %v, want not found", err)
	}
}
