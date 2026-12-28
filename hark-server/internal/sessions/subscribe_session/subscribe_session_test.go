package subscribe_session

import (
	"errors"
	"slices"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	a = "00000000-0000-7000-8000-00000000000a"
	b = "00000000-0000-7000-8000-00000000000b"
	c = "00000000-0000-7000-8000-00000000000c"
)

func id(raw string) events.SessionID {
	return storetest.Must(events.ParseSessionID(raw))
}

func list(raw string) events.SubscribedEvents {
	return storetest.Must(events.ParseSubscribedEvents(raw))
}

// reaches records that from's events reach to.
func reaches(from, to string, raw string) events.Subscribed {
	return events.Subscribed{SessionID: id(from), Subscriber: id(to), Events: list(raw)}
}

func given(t *testing.T, more ...core.Event) *core.EventStore {
	t.Helper()
	store := storetest.NewStore(t)
	storetest.Given(t, store, append([]core.Event{storetest.SessionCreated(a), storetest.SessionCreated(b), storetest.SessionCreated(c)}, more...)...)
	return store
}

func subscribe(t *testing.T, store *core.EventStore, subscriber, session string, raw ...string) (events.SubscribedEvents, error) {
	t.Helper()
	command, err := Parse(id(session), events.SpawnedBy(id(subscriber)), raw)
	if err != nil {
		t.Fatal(err)
	}
	return Handle(t.Context(), store, id(subscriber).Actor(), core.NoClient(), command)
}

func lastSaved(t *testing.T, store *core.EventStore) core.StoredEvent {
	t.Helper()
	saved := storetest.Saved(t, store)
	return saved[len(saved)-1]
}

func TestASessionSubscribesToEveryTurnEndByDefault(t *testing.T) {
	store := given(t)
	if _, err := subscribe(t, store, a, b); err != nil {
		t.Fatal(err)
	}
	got := lastSaved(t, store)
	want := `{"sessionId":"` + b + `","subscriber":"` + a + `","events":["turn-ended"]}`
	if got.Type != "subscribed.v1" || string(got.Data) != want || !slices.Equal(got.Tags, []string{"session:" + b, "subscriber:" + a}) {
		t.Errorf("got %s %s %v, want subscribed.v1 %s", got.Type, got.Data, got.Tags, want)
	}
}

func TestSubscribingAgainReplacesTheListAndTheSameListRecordsNothing(t *testing.T) {
	store := given(t, reaches(b, a, "turn-ended"))
	if _, err := subscribe(t, store, a, b, "turn-ended"); err != nil {
		t.Fatal(err)
	}
	before := len(storetest.Saved(t, store))
	if before != 4 {
		t.Fatalf("the same list recorded an event: %d saved", before)
	}
	if _, err := subscribe(t, store, a, b, "session-killed"); err != nil {
		t.Fatal(err)
	}
	if got := string(lastSaved(t, store).Data); got != `{"sessionId":"`+b+`","subscriber":"`+a+`","events":["session-killed"]}` {
		t.Errorf("got %s", got)
	}
}

func TestOnlyASessionCanSubscribe(t *testing.T) {
	if _, err := Parse(id(b), events.NoSpawner(), nil); !errors.Is(err, ErrNoSubscriber) {
		t.Errorf("got %v, want ErrNoSubscriber", err)
	}
	if _, err := Parse(id(b), events.SpawnedBy(id(a)), []string{"none"}); err == nil {
		t.Error("none: got no error")
	}
}

func TestASubscriptionIsRefusedToItselfAndToAMissingKilledOrArchivedSession(t *testing.T) {
	missing := "00000000-0000-7000-8000-0000000000ff"
	for _, test := range []struct {
		name       string
		given      []core.Event
		subscriber string
		session    string
		check      func(error) bool
	}{
		{"itself", nil, a, a, func(err error) bool { return errors.Is(err, ErrSelf) }},
		{"missing", nil, a, missing, func(err error) bool { return errors.As(err, new(sessions.ErrNotFound)) }},
		{"killed", []core.Event{events.SessionKilled{SessionID: id(b)}}, a, b, func(err error) bool { return errors.As(err, new(sessions.ErrKilled)) }},
		{"archived", []core.Event{events.SessionArchived{SessionID: id(b)}}, a, b, func(err error) bool { return errors.As(err, new(sessions.ErrArchived)) }},
		{"killed subscriber", []core.Event{events.SessionKilled{SessionID: id(a)}}, a, b, func(err error) bool { return errors.As(err, new(sessions.ErrKilled)) }},
		{"archived subscriber", []core.Event{events.SessionArchived{SessionID: id(a)}}, a, b, func(err error) bool { return errors.As(err, new(sessions.ErrArchived)) }},
	} {
		store := given(t, test.given...)
		if _, err := subscribe(t, store, test.subscriber, test.session); !test.check(err) {
			t.Errorf("%s: got %v", test.name, err)
		}
	}
}

func TestASubscriptionThatClosesALoopIsRefusedWithItsChain(t *testing.T) {
	store := given(t, reaches(a, c, "session-killed"), reaches(c, b, "turn-ended"))
	_, err := subscribe(t, store, a, b)
	var loop ErrLoop
	if !errors.As(err, &loop) || !slices.Equal(loop.Chain, []events.SessionID{id(a), id(c), id(b)}) {
		t.Fatalf("got %v, want a loop through %s", err, c)
	}
	if want := "subscribing to " + b + " would close a loop: your events already reach it (" + a + " → " + c + " → " + b + ")"; err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}

	storetest.Given(t, store, events.Unsubscribed{SessionID: id(c), Subscriber: id(b)})
	if _, err := subscribe(t, store, a, b); err != nil {
		t.Errorf("after the chain is broken: got %v", err)
	}
}

func TestOfTwoRacingSubscriptionsThatCloseALoopOnlyOneIsRecorded(t *testing.T) {
	store := given(t)
	command := storetest.Must(Parse(id(b), events.SpawnedBy(id(a)), nil))
	var state facts
	err := core.Execute(t.Context(), store, id(a).Actor(), core.NoClient(),
		func() ([]core.Event, error) {
			storetest.Given(t, store, reaches(a, b, "turn-ended"))
			return Decide(id(a).Actor(), command, state)
		},
		loaded(command, &state)...,
	)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("got %v, want a conflict", err)
	}
	if _, err := Handle(t.Context(), store, id(a).Actor(), core.NoClient(), command); !errors.As(err, new(ErrLoop)) {
		t.Errorf("the retry: got %v, want a loop", err)
	}
}
