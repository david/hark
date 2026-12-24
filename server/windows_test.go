package server_test

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hark/executor"
	"hark/server"
)

const (
	sessionA = "00000000-0000-7000-8000-000000000001"
	windowV  = "11111111-1111-4111-8111-111111111111"
	windowW  = "22222222-2222-4222-8222-222222222222"
)

// windowServer's every bash call waits for dir/go, saves its session's token in dir and prints the window it was given.
func windowServer(t *testing.T) (srv *testServer, dir string) {
	t.Helper()
	dir = t.TempDir()
	srv = startServer(t, func(cfg *server.Config) {
		cfg.Env = []string{"PATH=" + os.Getenv("PATH"), "HARK_WINDOW_ID=" + windowV}
		cfg.Middleware = []executor.Entry{{Sh: `until [ -e '` + dir + `/go' ]; do sleep 0.01; done
printf %s "$HARK_SESSION_TOKEN" > '` + dir + `'/$HARK_SESSION_ID
printf '{"exitCode":0,"stdout":"%s","stderr":""}' "${HARK_WINDOW_ID-unset}"`}}
	})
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
