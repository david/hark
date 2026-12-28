package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	client "github.com/david/hark/hark-client"
)

func TestEveryRequestNamesTheWindowAndAReconnectNamesTheSameOne(t *testing.T) {
	got := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.URL.Path + " " + r.Header.Get("Hark-Window")
		w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)
	const window = "11111111-1111-4111-8111-111111111111"
	c, err := client.New(srv.URL, "", "", "", client.WithWindow(window))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Send(t.Context(), "a", "hi"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lost := 0
	err = c.Follow(ctx, "/sessions/a/events", 0, func(client.Event) error { return nil }, func(state client.State, _ error) {
		if state == client.Reconnecting {
			if lost++; lost == 2 {
				cancel()
			}
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}

	close(got)
	requests := slices.Collect(func(yield func(string) bool) {
		for request := range got {
			if !yield(request) {
				return
			}
		}
	})
	want := []string{"/sessions/a/messages " + window, "/sessions/a/events " + window, "/sessions/a/events " + window}
	if !slices.Equal(requests, want) {
		t.Errorf("got %q, want %q", requests, want)
	}
}
