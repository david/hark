package server_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/servertest"
	"github.com/david/hark/hark-server/internal/server"
)

func TestAFollowerCatchesUpThenReceivesNewEventsLive(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	frames := srv.follow(t, "/events?follow=1", nil)

	srv.expectFrame(t, frames, "1")
	srv.expectFrame(t, frames, "2")
	srv.createSession(t)
	srv.expectFrame(t, frames, "3")
}

func TestAFollowerIsToldOnceItHasTheEventsThereWere(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://hark/events?follow=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got []string
	scanner := bufio.NewScanner(resp.Body)
	for len(got) < 4 && scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "id: ") || strings.HasPrefix(line, ":") {
			got = append(got, line)
		}
		if line == ": caught up" {
			srv.createSession(t)
		}
	}
	if want := []string{"id: 1", "id: 2", ": caught up", "id: 3"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAFollowerResumesAfterLastEventID(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	srv.createSession(t)

	frames := srv.follow(t, "/events?follow=1&since=0", http.Header{"Last-Event-ID": {"2"}})

	srv.expectFrame(t, frames, "3")
	srv.expectFrame(t, frames, "4")
	srv.createSession(t)
	srv.expectFrame(t, frames, "5")
}

func TestAFollowerOfASessionGetsOnlyItsEventsOfTheWantedTypes(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	srv.createSession(t)
	frames := srv.follow(t, "/sessions/00000000-0000-7000-8000-000000000002/events?follow=1&type=session-created", nil)
	srv.createSession(t)

	srv.expectFrame(t, frames, "3")
	select {
	case frame := <-frames:
		t.Fatalf("got frame %q, want none", frame)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAFollowerOfAForksHistoryGetsWhatItInheritedThenOnlyItsOwnEvents(t *testing.T) {
	srv := startServer(t)
	const original, fork = "/sessions/00000000-0000-7000-8000-000000000001", "/sessions/00000000-0000-7000-8000-000000000002"
	srv.createSession(t)
	srv.post(t, original+"/title", `{"title":"before"}`)
	srv.post(t, original+"/fork", `{"title":""}`)
	srv.post(t, original+"/title", `{"title":"after"}`)
	all := srv.follow(t, fork+"/events?history=1&follow=1", nil)
	resumed := srv.follow(t, fork+"/events?history=1&follow=1", http.Header{"Last-Event-ID": {"1"}})
	own := srv.follow(t, fork+"/events?follow=1", nil)
	srv.post(t, original+"/title", `{"title":"later"}`)
	srv.post(t, fork+"/title", `{"title":"mine"}`)

	for frames, want := range map[<-chan string][]string{all: {"1", "4", "5", "8"}, resumed: {"4", "5", "8"}, own: {"4", "5", "8"}} {
		for _, id := range want {
			srv.expectFrame(t, frames, id)
		}
	}
}

func TestShutdownEndsAFollowingStream(t *testing.T) {
	srv := startServer(t)
	frames := srv.follow(t, "/events?follow=1", nil)

	stopped := srv.stop()

	select {
	case _, open := <-frames:
		if open {
			t.Fatal("got a frame, want the stream to end")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream is still open 5s after shutdown")
	}
	if err := stopped; err != nil {
		t.Fatal(err)
	}
}

type testServer struct {
	http *http.Client
	stop func() error
}

func startServer(t *testing.T, configure ...func(*server.Config)) *testServer {
	t.Helper()
	return startServerUntil(t, context.Canceled, configure...)
}

// startServerUntil starts a server that ends for the given reason.
func startServerUntil(t *testing.T, end error, configure ...func(*server.Config)) *testServer {
	t.Helper()
	cfg := servertest.Config(t.TempDir(), harktest.IDs(), harktest.Clock())
	for _, change := range configure {
		change(&cfg)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	stopped := make(chan struct{})
	srv := &testServer{
		http: client.HTTP(cfg.Socket),
		stop: sync.OnceValue(func() error {
			cancel(end)
			return <-done
		}),
	}
	go func() {
		err := server.Run(ctx, cfg)
		close(stopped)
		done <- err
	}()
	t.Cleanup(func() { srv.stop() })
	if err := clienttest.WaitReady(cfg.Socket, stopped); err != nil {
		t.Fatal(err)
	}
	return srv
}

func (s *testServer) createSession(t *testing.T) {
	t.Helper()
	resp, err := s.http.Post("http://hark/sessions", "application/json", strings.NewReader(`{"cwd":"`+t.TempDir()+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("got %s, want 201", resp.Status)
	}
}

func (s *testServer) post(t *testing.T, path, body string) {
	t.Helper()
	resp, err := s.http.Post("http://hark"+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("POST %s: got %s", path, resp.Status)
	}
}

// follow sends each frame's id on the channel, and closes it when the stream ends.
func (s *testServer) follow(t *testing.T, path string, header http.Header) <-chan string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://hark"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	resp, err := s.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("got %s %s, want 200", resp.Status, body)
	}
	frames := make(chan string, 16)
	go func() {
		defer close(frames)
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			if id, ok := strings.CutPrefix(scanner.Text(), "id: "); ok {
				frames <- id
			}
		}
	}()
	return frames
}

func (s *testServer) expectFrame(t *testing.T, frames <-chan string, want string) {
	t.Helper()
	select {
	case got := <-frames:
		if got != want {
			t.Fatalf("got frame %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no frame %q after 5s", want)
	}
}
