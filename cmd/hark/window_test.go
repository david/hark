package main

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"hark/client"
	"hark/harktest"
	"hark/harktest/servertest"
)

const testSession = "00000000-0000-7000-8000-000000000001"

func followUntil(t *testing.T, c *client.Client, path string, live func(), done func(client.Event) bool) []client.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), awaitTimeout)
	defer cancel()
	var seen []client.Event
	finished := false
	c.Follow(ctx, path, 0, func(e client.Event) error {
		seen = append(seen, e)
		if done(e) {
			finished = true
			cancel()
		}
		return nil
	}, func(state client.State, _ error) {
		if state == client.Live {
			live()
		}
	})
	if !finished {
		t.Fatalf("the stream ended early, after %+v", seen)
	}
	return seen
}

func TestAnAgentSendsAnEventToTheWindowItsUserTypedIn(t *testing.T) {
	dir, err := os.MkdirTemp("", "hark")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cfg := servertest.Config(dir, harktest.IDs(), harktest.Clock())
	serve(t, cfg)
	window, err := client.New(cfg.Socket, "", "", "", client.WithWindow("11111111-1111-4111-8111-111111111111"))
	if err != nil {
		t.Fatal(err)
	}
	script := `bash {"command":"hark events append --session $HARK_SESSION_ID --window $HARK_WINDOW_ID --type client:note --payload '{\"a\": 1}'","description":"Send an event to the window"}` + "\nreply-stdout\n"
	if _, err := window.NewSession(t.Context(), client.NewSession{Runtime: "scripted", Script: script, Cwd: dir}); err != nil {
		t.Fatal(err)
	}

	seen := followUntil(t, window, "/sessions/"+testSession+"/events", func() {
		if _, err := window.Send(t.Context(), testSession, "go"); err != nil {
			t.Error(err)
		}
	}, func(e client.Event) bool { return e.Name() == "turn-ended" })

	var notes, replies []client.Event
	for _, e := range seen {
		switch e.Name() {
		case "client:note":
			notes = append(notes, e)
		case "assistant-text-appended":
			replies = append(replies, e)
		}
	}
	if len(notes) != 1 || !notes[0].Transient() || string(notes[0].Data) != `{"sessionId":"`+testSession+`","payload":{"a":1}}` || string(notes[0].Metadata) != `{"actor":"session:`+testSession+`","client":"none"}` {
		t.Errorf("the window got %+v, want the event once, with no position", notes)
	}
	if len(replies) != 1 || !strings.Contains(string(replies[0].Data), `"text":"{\"delivered\":true}\n"`) {
		t.Errorf("the command printed %+v", replies)
	}
}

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
	followUntil(t, c, events, func() {
		if _, err := c.Send(ctx, testSession, "go"); err != nil {
			t.Error(err)
		}
	}, func(e client.Event) bool { return e.Name() == "turn-ended" })

	inWindow, err := client.New(socket, "", "", "", client.WithWindow(window))
	if err != nil {
		t.Fatal(err)
	}
	followUntil(t, inWindow, events, func() {
		if _, err := c.Call(ctx, http.MethodPost, events, map[string]any{"type": "client:note", "payload": map[string]int{}, "window": window}); err != nil {
			t.Error(err)
		}
	}, func(e client.Event) bool { return e.Name() == "client:note" })

	limits := false
	for _, e := range followUntil(t, inWindow, events, func() {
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
