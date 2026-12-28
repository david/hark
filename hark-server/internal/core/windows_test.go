package core

import (
	"testing"

	"github.com/david/hark/hark-server/internal/harktest"
)

func window(t *testing.T, raw string) WindowID {
	t.Helper()
	id, err := ParseWindowID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func deliver(t *testing.T, windows *Windows, to WindowID, session, used string) error {
	t.Helper()
	return windows.Deliver(to, UserActor(), NoClient(), reported{used, session})
}

func TestAnEventForAWindowReachesOnlyThatWindowWhileItFollowsTheSession(t *testing.T) {
	windows := NewWindows(harktest.Clock())
	v, w := window(t, "11111111-1111-4111-8111-111111111111"), window(t, "22222222-2222-4222-8222-222222222222")
	of := QueryItem{Tags: []string{"session:1"}}
	if deliver(t, windows, v, "session:1", "early") != ErrWindowNotFollowing {
		t.Error("delivered to a window that doesn't follow yet")
	}
	inV, stop := windows.Follow(v, of)
	inW, _ := windows.Follow(w, of)
	assertWaiting(t, inV, "")

	if deliver(t, windows, v, "session:1", "a") != nil || deliver(t, windows, v, "session:1", "b") != nil {
		t.Error("not delivered")
	}
	if deliver(t, windows, v, "session:2", "c") != ErrWindowNotFollowing {
		t.Error("delivered an event of a session the window doesn't follow")
	}
	assertWaiting(t, inV, "a")
	assertWaiting(t, inV, "b")
	assertWaiting(t, inV, "")
	assertWaiting(t, inW, "")

	again, _ := windows.Follow(v, of)
	assertWaiting(t, again, "")
	stop()
	if deliver(t, windows, v, "session:1", "d") != nil {
		t.Error("not delivered to the window's new connection")
	}
	assertWaiting(t, inV, "")
	assertWaiting(t, again, "d")
}

func TestAWindowThatTakesNothingIsReportedOnceItIsTooFarBehind(t *testing.T) {
	windows := NewWindows(harktest.Clock())
	v := window(t, "11111111-1111-4111-8111-111111111111")
	windows.Follow(v, QueryItem{})
	for range windowBacklog {
		if deliver(t, windows, v, "session:1", "a") != nil {
			t.Fatal("not delivered")
		}
	}
	if deliver(t, windows, v, "session:1", "a") != ErrWindowBehind {
		t.Error("a window that is too far behind isn't reported as such")
	}
	windows.Follow(v, QueryItem{})
	if deliver(t, windows, v, "session:1", "a") != nil {
		t.Error("a stuck connection keeps the event from the window's new one")
	}
}
