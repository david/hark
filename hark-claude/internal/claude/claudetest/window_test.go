package claudetest_test

import (
	"net/http"
	"testing"
	"time"

	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/clienttest"
)

const testSession = "00000000-0000-7000-8000-000000000001"

func TestAnEventForAWindowLeavesTheRateLimitsForLaterFollowers(t *testing.T) {
	socket := serveFakeClaude(t, "rate_limit_windows")
	c, err := client.New(socket, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := c.Call(ctx, http.MethodPost, "/sessions", map[string]string{"cwd": t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	window := "11111111-1111-4111-8111-111111111111"
	events := "/sessions/" + testSession + "/events"
	clienttest.FollowUntil(t, c, events, func() {
		if _, err := c.Send(ctx, testSession, "go"); err != nil {
			t.Error(err)
		}
	}, func(e client.Event) bool { return e.Name() == "turn-ended" })

	inWindow, err := client.New(socket, "", "", "", client.WithWindow(window))
	if err != nil {
		t.Fatal(err)
	}
	clienttest.FollowUntil(t, inWindow, events, func() {
		if _, err := c.Call(ctx, http.MethodPost, events, map[string]any{"type": "client:note", "payload": map[string]int{}, "window": window}); err != nil {
			t.Error(err)
		}
	}, func(e client.Event) bool { return e.Name() == "client:note" })

	limits := false
	for _, e := range clienttest.FollowUntil(t, inWindow, events, func() {
		time.AfterFunc(200*time.Millisecond, func() {
			c.Call(ctx, http.MethodPost, events, map[string]any{"type": "client:end", "payload": map[string]int{}})
		})
	}, func(e client.Event) bool { return e.Name() == "client:end" }) {
		switch e.Name() {
		case "rate-limit-observed":
			limits = true
		case "client:note":
			t.Error("a window that follows later got the event")
		}
	}
	if !limits {
		t.Error("a window that follows later didn't get the rate limits")
	}
}
