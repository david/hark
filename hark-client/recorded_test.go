package client_test

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	api "github.com/david/hark/hark-api"
	"github.com/david/hark/hark-api/recorded"
	client "github.com/david/hark/hark-client"
)

var update = flag.Bool("update", false, "write the recorded requests anew, from what the client sends")

func TestTheClientsRequestsAreAsRecorded(t *testing.T) {
	const window = "11111111-1111-4111-8111-111111111111"
	srv := recorded.NewRecorder(t, map[string]string{
		"/sessions":          `[]`,
		"/sessions/a/events": "id: 7\nevent: e\ndata: {\"position\":7}\n\n",
	})
	created := recorded.NewRecorder(t, nil)
	open := func(srv *recorded.Recorder, sessionToken string, options ...client.Option) *client.Client {
		c, err := client.New(srv.URL, "my-client", sessionToken, "the-server-token", options...)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := open(srv, "")
	full := api.NewSession{Title: "Fix it", Runtime: "scripted", Model: "opus", Effort: "high", Cwd: "/home/you", SystemPrompt: "Be brief.", Script: "reply ok\n"}

	var got []recorded.Sent
	record := func(by string, from *recorded.Recorder, call func() error) {
		t.Helper()
		if err := call(); err != nil {
			t.Fatalf("%s: %v", by, err)
		}
		got = append(got, recorded.Sent{By: by, Requests: from.Take()})
	}
	record("Sessions", srv, func() error { _, err := c.Sessions(t.Context()); return err })
	record("NewSession", created, func() error { _, err := open(created, "").NewSession(t.Context(), full); return err })
	record("NewSession of the defaults", created, func() error {
		_, err := open(created, "").NewSession(t.Context(), api.NewSession{})
		return err
	})
	record("CheckNewSession", srv, func() error { _, err := c.CheckNewSession(t.Context(), full); return err })
	record("CheckNewSession of the defaults", srv, func() error { _, err := c.CheckNewSession(t.Context(), api.NewSession{}); return err })
	record("Session", srv, func() error { _, err := c.Session(t.Context(), "a/b"); return err })
	record("Send", srv, func() error { _, err := c.Send(t.Context(), "a", "hello"); return err })
	record("Send with images, from a window", srv, func() error {
		_, err := open(srv, "", client.WithWindow(window)).Send(t.Context(), "a", "see [image 3]", api.Image{Number: 3, Data: []byte("GIF89a")})
		return err
	})
	record("Send from a schedule", srv, func() error {
		_, err := open(srv, "", client.WithSchedule("nightly:check-passed")).Send(t.Context(), "a", "hello")
		return err
	})
	record("Send from a session", srv, func() error { _, err := open(srv, "the-session-token").Send(t.Context(), "a", "hello"); return err })
	record("NextImage", srv, func() error { _, err := c.NextImage(t.Context(), "a"); return err })
	record("Image", srv, func() error { _, err := c.Image(t.Context(), "0a"); return err })
	record("Interrupt", srv, func() error { _, err := c.Interrupt(t.Context(), "a"); return err })
	record("Archive", srv, func() error { _, err := c.Archive(t.Context(), "a"); return err })
	record("AppendEvent", srv, func() error {
		return c.AppendEvent(t.Context(), "a", "client:note", map[string]int{"n": 1})
	})
	record("Compact", srv, func() error { _, err := c.Compact(t.Context(), "a"); return err })
	record("Head", srv, func() error { _, err := c.Head(t.Context(), "/sessions/a/events", 5); return err })
	record("Stream", srv, func() error {
		return c.Stream(t.Context(), "/sessions/a/events?type=turn-ended", func(client.Frame) error { return nil })
	})
	record("Call", srv, func() error {
		_, err := c.Call(t.Context(), http.MethodPost, "/sessions/a/title", map[string]string{"title": "x"})
		return err
	})
	record("Follow, and again once the stream ended", srv, func() error {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := 0
		err := c.Follow(ctx, "/sessions/a/events?history=1", 0, func(client.Event) error { return nil }, func(state client.State, _ error) {
			if state == client.Reconnecting {
				if ended++; ended == 2 {
					cancel()
				}
			}
		})
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	})

	recorded.Check(t, "../hark-api/recorded", recorded.ClientRequestsFile, *update, got)
	for method := range reflect.TypeFor[*client.Client]().Methods() {
		if !slices.ContainsFunc(got, func(s recorded.Sent) bool {
			return strings.FieldsFunc(s.By, func(r rune) bool { return r == ' ' || r == ',' })[0] == method.Name
		}) {
			t.Errorf("the function %s has no recording", method.Name)
		}
	}
}
