package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFollowBacksOffUntilTheServerSendsSomething(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want []time.Duration
	}{
		{"a stream that ends at once", "", []time.Duration{200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1600 * time.Millisecond, 3200 * time.Millisecond, 5 * time.Second, 5 * time.Second}},
		{"a stream that ends with an error frame", "event: error\ndata: {\"error\":\"database is locked\"}\n\n", []time.Duration{200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1600 * time.Millisecond, 3200 * time.Millisecond, 5 * time.Second, 5 * time.Second}},
		{"a stream that sends a keepalive first", ": keepalive\n\n", slices.Repeat([]time.Duration{200 * time.Millisecond}, 7)},
		{"a stream that sends an event first", "id: 1\nevent: e.v1\ndata: {\"position\":1,\"type\":\"e.v1\"}\n\n", slices.Repeat([]time.Duration{200 * time.Millisecond}, 7)},
	} {
		t.Run(test.name, func(t *testing.T) {
			socket := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, test.body)
			})
			c, err := New(socket, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var delays []time.Duration
			c.pause = func(_ context.Context, d time.Duration) error {
				if delays = append(delays, d); len(delays) == len(test.want) {
					cancel()
				}
				return ctx.Err()
			}
			c.Follow(ctx, "/events", 0, func(Event) error { return nil }, func(State, error) {})
			if !slices.Equal(delays, test.want) {
				t.Errorf("delays %v, want %v", delays, test.want)
			}
		})
	}
}

func TestFollowPassesOnTransientEventsAndNeverResumesFromThem(t *testing.T) {
	frame := func(position int) string {
		if position == 0 {
			return "event: e.v1\ndata: {\"type\":\"e.v1\"}\n\n"
		}
		return fmt.Sprintf("id: %d\nevent: e.v1\ndata: {\"position\":%d,\"type\":\"e.v1\"}\n\n", position, position)
	}
	var resumedFrom []string
	socket := serve(t, func(w http.ResponseWriter, r *http.Request) {
		resumedFrom = append(resumedFrom, r.Header.Get("Last-Event-ID"))
		w.Header().Set("Content-Type", "text/event-stream")
		if len(resumedFrom) == 1 {
			fmt.Fprint(w, frame(0), frame(5), frame(0))
			return
		}
		fmt.Fprint(w, frame(0), frame(5), frame(6))
	})
	c, err := New(socket, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	c.pause = func(context.Context, time.Duration) error { return nil }
	var positions []int64
	stop := errors.New("stop")
	err = c.Follow(t.Context(), "/events", 3, func(e Event) error {
		if positions = append(positions, e.Position); e.Position == 6 {
			return stop
		}
		return nil
	}, func(State, error) {})
	if err != stop || !slices.Equal(positions, []int64{0, 5, 0, 0, 6}) || !slices.Equal(resumedFrom, []string{"3", "5"}) {
		t.Errorf("got %v at %v, resumed from %q; want 0 5 0, then 0 6, resumed from 5", err, positions, resumedFrom)
	}
}

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return socket
}
