package server_test

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/server"
)

const (
	sessionA = "00000000-0000-7000-8000-000000000001"
	windowV  = "11111111-1111-4111-8111-111111111111"
	windowW  = "22222222-2222-4222-8222-222222222222"
)

// windowServer's every bash call waits for dir/go, saves its session's token in dir and prints the window it was given.
func windowServer(t *testing.T, configure ...func(*server.Config)) (srv *testServer, dir string) {
	t.Helper()
	dir = t.TempDir()
	srv = startServer(t, append([]func(*server.Config){func(cfg *server.Config) {
		cfg.Env = []string{"PATH=" + os.Getenv("PATH"), "HARK_WINDOW_ID=" + windowV}
		cfg.Middleware = []protocol.Middleware{{Sh: `until [ -e '` + dir + `/go' ]; do sleep 0.01; done
printf %s "$HARK_SESSION_TOKEN" > '` + dir + `'/$HARK_SESSION_ID
printf '{"exitCode":0,"stdout":"%s","stderr":""}' "${HARK_WINDOW_ID-unset}"`}}
	}}, configure...)...)
	return srv, dir
}

func open(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (s *testServer) request(t *testing.T, method, path, body string, header ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://hark"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for pair := range slices.Chunk(header, 2) {
		req.Header.Set(pair[0], pair[1])
	}
	resp, err := s.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, strings.TrimSpace(string(got))
}

func (s *testServer) newScripted(t *testing.T, turns int) {
	t.Helper()
	script := strings.Repeat("bash {\"command\":\"true\",\"description\":\"Print the window\"}\n---\n", turns)
	body, err := json.Marshal(map[string]string{"cwd": t.TempDir(), "runtime": "scripted", "script": strings.TrimSuffix(script, "---\n")})
	if err != nil {
		t.Fatal(err)
	}
	if status, got := s.request(t, "POST", "/sessions", string(body)); status != http.StatusCreated {
		t.Fatalf("creating a session: %d %s", status, got)
	}
}

func (s *testServer) say(t *testing.T, session string, header ...string) {
	t.Helper()
	if status, got := s.request(t, "POST", "/sessions/"+session+"/messages", `{"text":"go"}`, header...); status != http.StatusCreated {
		t.Fatalf("sending a message: %d %s", status, got)
	}
}

// awaitTypes waits for n events of a type in the session and returns every such event's data.
func (s *testServer) awaitTypes(t *testing.T, session, eventType string, n int) []string {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		_, body := s.request(t, "GET", "/sessions/"+session+"/events?type="+eventType, "")
		var found []string
		for line := range strings.Lines(body) {
			if data, ok := strings.CutPrefix(line, "data: "); ok {
				found = append(found, strings.TrimSpace(data))
			}
		}
		if len(found) >= n {
			return found
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s has %d %s events after 30s, want %d", session, len(found), eventType, n)
		}
	}
}

func (s *testServer) expectWindow(t *testing.T, session string, turn int, want string) {
	t.Helper()
	s.awaitTypes(t, session, "turn-ended", turn)
	calls := s.awaitTypes(t, session, "tool-call-completed", turn)
	if !strings.Contains(calls[turn-1], `"stdout":"`+want+`"`) {
		t.Errorf("turn %d's bash got %s, want the window %s", turn, calls[turn-1], want)
	}
}

func TestATurnsBashGetsTheWindowOfTheLastMessageThatHasOne(t *testing.T) {
	srv, dir := windowServer(t)
	srv.newScripted(t, 3)
	srv.say(t, sessionA, "Hark-Window", windowV)
	srv.awaitTypes(t, sessionA, "turn-started", 1)
	srv.say(t, sessionA, "Hark-Window", windowV)
	srv.say(t, sessionA, "Hark-Window", windowW)
	srv.say(t, sessionA)
	open(t, dir)

	srv.expectWindow(t, sessionA, 1, windowV)
	srv.expectWindow(t, sessionA, 2, windowW)
	srv.say(t, sessionA)
	srv.expectWindow(t, sessionA, 3, "unset")

	if all := strings.Join(srv.awaitTypes(t, sessionA, "message-received,turn-started,tool-call-requested", 1), "\n"); strings.Contains(all, windowV) || strings.Contains(all, windowW) {
		t.Errorf("a window ID is stored:\n%s", all)
	}
}

func TestAMessageFromASessionBringsNoWindow(t *testing.T) {
	srv, dir := windowServer(t)
	open(t, dir)
	srv.newScripted(t, 2)
	srv.say(t, sessionA, "Hark-Window", windowV)
	srv.expectWindow(t, sessionA, 1, windowV)
	token, err := os.ReadFile(filepath.Join(dir, sessionA))
	if err != nil {
		t.Fatal(err)
	}

	srv.say(t, sessionA, "Hark-Window", windowV, "Hark-Session-Token", string(token))

	srv.expectWindow(t, sessionA, 2, "unset")
}

func TestABadWindowIDIsRefused(t *testing.T) {
	srv := startServer(t)
	for _, bad := range []string{"nope", "00000000-0000-0000-0000-000000000000"} {
		if status, got := srv.request(t, "GET", "/version", "", "Hark-Window", bad); status != http.StatusBadRequest || got != `{"error":"invalid window ID \"`+bad+`\""}` {
			t.Errorf("%s: got %d %s", bad, status, got)
		}
	}
}

// showing follows a session as the window does, and sends each frame's data that has no position.
func (s *testServer) showing(t *testing.T, session, window string, params ...string) (frames <-chan string, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, "GET", "http://hark/sessions/"+session+"/events?"+strings.Join(append(params, "follow=1"), "&"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Hark-Window", window)
	resp, err := s.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 16)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok && !strings.HasPrefix(data, `{"position":`) {
				out <- data
			}
		}
	}()
	t.Cleanup(cancel)
	return out, cancel
}

func (s *testServer) deliver(t *testing.T, session, window string, header ...string) (int, string) {
	t.Helper()
	return s.request(t, "POST", "/sessions/"+session+"/events", `{"type":"client:note","payload":{},"window":"`+window+`"}`, header...)
}

func (s *testServer) expectDelivery(t *testing.T, session, window string, header ...string) {
	t.Helper()
	if status, got := s.deliver(t, session, window, header...); status != http.StatusOK || got != `{"delivered":true}` {
		t.Errorf("delivering got %d %s", status, got)
	}
}

func (s *testServer) expectNotShown(t *testing.T, session, window string) {
	t.Helper()
	want := `{"error":"window ` + window + ` isn't showing session ` + session + `: it was closed, shows another session, or is reconnecting; try again in a few seconds"}`
	if status, got := s.deliver(t, session, window); status != http.StatusConflict || got != want {
		t.Errorf("got %d %s, want 409 %s", status, got, want)
	}
}

// awaitGone waits until the server has noticed that the window's connection ended.
func (s *testServer) awaitGone(t *testing.T, session, window string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, got := s.deliver(t, session, window); strings.Contains(got, "isn't showing session") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the window still counts as connected after 30s")
		}
	}
}

func expectNote(t *testing.T, frames <-chan string) {
	t.Helper()
	expectNoteOf(t, sessionA, frames)
}

func expectNoteOf(t *testing.T, session string, frames <-chan string) {
	t.Helper()
	select {
	case got := <-frames:
		if !strings.HasPrefix(got, `{"type":"client:note","tags":["session:`+session+`"],"data":{"sessionId":"`+session+`","payload":{}},`) {
			t.Errorf("got %s", got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no event after 30s")
	}
}

func expectNothing(t *testing.T, frames <-chan string) {
	t.Helper()
	select {
	case got := <-frames:
		t.Errorf("got %s, want nothing", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAnEventForAWindowReachesOnlyThatWindowAndIsNotStored(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	inV, _ := srv.showing(t, sessionA, windowV)
	inW, _ := srv.showing(t, sessionA, windowW)

	srv.expectDelivery(t, sessionA, windowV)

	expectNote(t, inV)
	expectNothing(t, inV)
	expectNothing(t, inW)
	later, _ := srv.showing(t, sessionA, windowV)
	expectNothing(t, later)
	if _, body := srv.request(t, "GET", "/events", ""); strings.Contains(body, "client:note") {
		t.Errorf("the event is stored:\n%s", body)
	}
}

func TestAnEventForAWindowThatIsNotShowingTheSessionIsRefused(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	srv.createSession(t)
	const sessionB = "00000000-0000-7000-8000-000000000002"
	srv.expectNotShown(t, sessionA, windowV)
	other, _ := srv.showing(t, sessionB, windowV)
	srv.follow(t, "/events?follow=1", http.Header{"Hark-Window": {windowV}})
	srv.expectNotShown(t, sessionA, windowV)
	expectNothing(t, other)

	if status, got := srv.deliver(t, "00000000-0000-7000-8000-000000000099", windowV); status != http.StatusNotFound || got != `{"error":"session 00000000-0000-7000-8000-000000000099 not found"}` {
		t.Errorf("a missing session: got %d %s", status, got)
	}
	for _, bad := range []string{"", "nope"} {
		if status, got := srv.deliver(t, sessionA, bad); status != http.StatusBadRequest {
			t.Errorf("window %q: got %d %s", bad, status, got)
		}
	}
}

func TestAWindowThatReconnectsIsReachedAgainByTheSameID(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	_, stop := srv.showing(t, sessionA, windowV)
	srv.expectDelivery(t, sessionA, windowV)
	stop()
	srv.awaitGone(t, sessionA, windowV)
	srv.expectNotShown(t, sessionA, windowV)

	again, _ := srv.showing(t, sessionA, windowV)
	expectNothing(t, again)
	srv.expectDelivery(t, sessionA, windowV)
	expectNote(t, again)
}

func TestOnlyTheSessionAWindowShowsMaySendToIt(t *testing.T) {
	srv, dir := windowServer(t)
	open(t, dir)
	srv.newScripted(t, 1)
	srv.say(t, sessionA)
	srv.expectWindow(t, sessionA, 1, "unset")
	token, err := os.ReadFile(filepath.Join(dir, sessionA))
	if err != nil {
		t.Fatal(err)
	}
	_, created := srv.request(t, "POST", "/sessions", `{"cwd":"`+t.TempDir()+`"}`)
	sessionB := strings.Split(created, `"`)[3]
	inA, _ := srv.showing(t, sessionA, windowV)
	inB, _ := srv.showing(t, sessionB, windowW)

	if status, got := srv.deliver(t, sessionB, windowW, "Hark-Session-Token", string(token)); status != http.StatusForbidden || got != `{"error":"a session can send events only to windows that show it: --session must be the calling session"}` {
		t.Errorf("another session: got %d %s", status, got)
	}
	expectNothing(t, inB)
	srv.expectDelivery(t, sessionA, windowV, "Hark-Session-Token", string(token))
	expectNote(t, inA)
	srv.expectDelivery(t, sessionB, windowW)
}

func TestAForkInheritsNoWindowAndIsReachedOnAStreamWithItsHistory(t *testing.T) {
	srv, dir := windowServer(t)
	open(t, dir)
	srv.newScripted(t, 3)
	inOriginal, _ := srv.showing(t, sessionA, windowV, "history=1")
	srv.say(t, sessionA, "Hark-Window", windowV)
	srv.expectWindow(t, sessionA, 1, windowV)
	status, created := srv.request(t, "POST", "/sessions/"+sessionA+"/fork", `{}`)
	if status != http.StatusCreated {
		t.Fatalf("forking: %d %s", status, created)
	}
	fork := strings.Split(created, `"`)[3]

	srv.expectNotShown(t, fork, windowV)
	srv.say(t, fork)
	srv.expectWindow(t, fork, 1, "unset")
	srv.say(t, fork, "Hark-Window", windowW)
	srv.expectWindow(t, fork, 2, windowW)

	inFork, _ := srv.showing(t, fork, windowW, "history=1")
	srv.expectDelivery(t, fork, windowW)
	expectNoteOf(t, fork, inFork)
	expectNothing(t, inOriginal)
	srv.expectNotShown(t, sessionA, windowW)
	srv.expectDelivery(t, sessionA, windowV)
	expectNote(t, inOriginal)
	expectNothing(t, inFork)
	later, _ := srv.showing(t, fork, windowW, "history=1")
	expectNothing(t, later)
}

func TestAStreamOfSomeTypesGetsOnlyThoseEventsForItsWindow(t *testing.T) {
	srv := startServer(t)
	srv.createSession(t)
	other, _ := srv.showing(t, sessionA, windowV, "type=turn-ended")
	srv.expectNotShown(t, sessionA, windowV)
	expectNothing(t, other)
	named, _ := srv.showing(t, sessionA, windowV, "type=turn-ended,client:note")
	srv.expectDelivery(t, sessionA, windowV)
	expectNote(t, named)
}

func TestAWindowKeepsItsIDWhenTheServerRestarts(t *testing.T) {
	var first server.Config
	srv, dir := windowServer(t, func(cfg *server.Config) { first = *cfg })
	open(t, dir)
	srv.newScripted(t, 2)
	srv.showing(t, sessionA, windowV)
	srv.say(t, sessionA, "Hark-Window", windowV)
	srv.expectWindow(t, sessionA, 1, windowV)
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}

	srv = startServer(t, func(cfg *server.Config) { *cfg = first })
	srv.expectNotShown(t, sessionA, windowV)
	again, _ := srv.showing(t, sessionA, windowV)
	srv.say(t, sessionA, "Hark-Window", windowV)
	srv.expectWindow(t, sessionA, 2, windowV)
	srv.expectDelivery(t, sessionA, windowV)
	expectNote(t, again)
}
