package core

import (
	"fmt"
	"testing"

	"github.com/david/hark/hark-server/internal/harktest"
)

type reported struct {
	Used    string `json:"used"`
	Session string `json:"session"`
}

func (reported) Type() string  { return "reported.v1" }
func (r reported) Tags() []Tag { return []Tag{{r.Session}} }

func publish(t *testing.T, transients *Transients, session, used string) {
	t.Helper()
	if err := transients.Publish(SystemActor(), NoClient(), reported{used, session}); err != nil {
		t.Fatal(err)
	}
}

func assertWaiting(t *testing.T, follower <-chan StoredEvent, want string) {
	t.Helper()
	got := ""
	select {
	case event := <-follower:
		got = string(event.Data)
	default:
	}
	if want != "" {
		want = fmt.Sprintf(`{"used":%q,"session":"session:1"}`, want)
	}
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestATransientEventReachesTheFollowersItMatchesAndTheLatestReachesLaterOnes(t *testing.T) {
	transients := NewTransients(harktest.Clock())
	of := func(types, tags []string) <-chan StoredEvent {
		follower, _ := transients.Follow(QueryItem{Types: types, Tags: tags})
		return follower
	}
	all := of(nil, nil)
	assertWaiting(t, all, "")

	publish(t, transients, "session:1", "10%")

	assertWaiting(t, all, "10%")
	assertWaiting(t, all, "")
	assertWaiting(t, of([]string{"other.v1", "reported.v1"}, []string{"session:1"}), "10%")
	assertWaiting(t, of([]string{"other.v1"}, nil), "")
	assertWaiting(t, of(nil, []string{"session:2"}), "")
	first := of(nil, []string{"session:1"})
	publish(t, transients, "session:2", "11%")
	assertWaiting(t, first, "10%")
	assertWaiting(t, first, "")
	assertWaiting(t, of(nil, []string{"session:1"}), "")
}

func TestAFollowerThatTakesNothingHoldsUpNobodyAndThenGetsTheLatest(t *testing.T) {
	transients := NewTransients(harktest.Clock())
	stuck, stop := transients.Follow(QueryItem{})
	other, _ := transients.Follow(QueryItem{})
	for i := range 100 {
		used := fmt.Sprintf("%d%%", i)
		publish(t, transients, "session:1", used)
		assertWaiting(t, other, used)
	}
	assertWaiting(t, stuck, "99%")

	stop()
	publish(t, transients, "session:1", "100%")
	assertWaiting(t, stuck, "")
}
