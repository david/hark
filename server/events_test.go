package server_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"hark/client"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/server"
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
	cfg := servertest.Config(t.TempDir(), harktest.IDs(), harktest.Clock())
	for _, change := range configure {
		change(&cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	stopped := make(chan struct{})
	srv := &testServer{
		http: client.HTTP(cfg.Socket),
		stop: sync.OnceValue(func() error {
			cancel()
			return <-done
		}),
	}
	go func() {
		err := server.Run(ctx, cfg)
		close(stopped)
		done <- err
	}()
	t.Cleanup(func() { srv.stop() })
	if err := servertest.WaitReady(cfg.Socket, stopped); err != nil {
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
