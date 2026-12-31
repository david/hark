package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

// A session's turn writes its token to a file, so the test can create sessions as that session.
func (s *testServer) tokenOf(c *client.Client, id string) *client.Client {
	s.t.Helper()
	if _, err := c.Send(s.t.Context(), id, "token"); err != nil {
		s.t.Fatal(err)
	}
	s.await(id, "turn-ended", 1)
	as, err := client.New(s.Socket, "test", readFile(s.t, filepath.Join(s.dir, id+".token")), "")
	if err != nil {
		s.t.Fatal(err)
	}
	return as
}

func (s *testServer) newSession(c *client.Client, script string) string {
	s.t.Helper()
	id, err := c.NewSession(s.t.Context(), api.NewSession{Title: "a worker", Runtime: "scripted", Script: script, Cwd: s.dir})
	if err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s *testServer) post(c *client.Client, path string) {
	s.t.Helper()
	if out, err := c.Call(s.t.Context(), "POST", path, nil); err != nil || strings.Contains(string(out), `"error"`) {
		s.t.Fatalf("POST %s: %s %v", path, out, err)
	}
}

// saveToken is the script of a turn that lets tokenOf act as its session.
func (s *testServer) saveToken() string {
	return "bash {\"command\":\"printf %s \\\"$HARK_SESSION_TOKEN\\\" > \\\"" + s.dir + "/$HARK_SESSION_ID.token\\\"\",\"description\":\"Save the token\"}\nreply saved\n"
}

func TestTheStatusBarCountsWorkersLive(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	token := s.saveToken()
	gate := func(name string) string {
		return "bash {\"command\":\"while [ ! -e '" + filepath.Join(s.dir, name) + "' ]; do sleep 0.01; done\",\"description\":\"Wait for the gate\"}\nreply through\n"
	}
	open := func(name string) {
		if err := os.WriteFile(filepath.Join(s.dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	root := s.newSession(c, token)
	asRoot := s.tokenOf(c, root)
	worker := s.newSession(asRoot, token)
	busy := s.newSession(asRoot, gate("busy")+"---\n"+gate("again"))
	for _, child := range []string{worker, busy} {
		s.post(asRoot, "/sessions/"+child+"/unsubscribe")
	}
	s.newSession(s.tokenOf(c, worker), "reply hi\n")
	if _, err := c.Send(t.Context(), busy, "wait"); err != nil {
		t.Fatal(err)
	}
	s.await(busy, "tool-call-requested", 1)
	running := s.newSession(c, gate("running"))
	if _, err := c.Send(t.Context(), running, "wait"); err != nil {
		t.Fatal(err)
	}
	s.await(running, "tool-call-requested", 1)

	a := attach(t, s.env(), root)
	a.waitFor(t, barOf(root, "workers 3 (1) · scripted · context 100%"))

	open("busy")
	s.await(busy, "turn-ended", 1)
	a.waitFor(t, barOf(root, "workers 3 · scripted · context 100%"))

	if _, err := c.Send(t.Context(), busy, "again"); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, barOf(root, "workers 3 (1) · scripted · context 100%"))
	open("again")
	s.await(busy, "turn-ended", 2)
	a.waitFor(t, barOf(root, "workers 3 · scripted · context 100%"))

	s.post(c, "/sessions/"+worker+"/archive")
	a.waitFor(t, barOf(root, "workers 1 · scripted · context 100%"))
}

func TestTheCountsAppearOnceAlreadyRight(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	root := s.newSession(c, s.saveToken())
	asRoot := s.tokenOf(c, root)
	worker := func(script string) string {
		t.Helper()
		id := s.newSession(asRoot, script)
		s.post(asRoot, "/sessions/"+id+"/unsubscribe")
		return id
	}
	for range 15 {
		id := worker("reply hi\n")
		if _, err := c.Send(t.Context(), id, "hi"); err != nil {
			t.Fatal(err)
		}
		s.await(id, "turn-ended", 1)
		s.post(c, "/sessions/"+id+"/archive")
	}
	busy := worker("bash {\"command\":\"while [ ! -e '" + filepath.Join(s.dir, "go") + "' ]; do sleep 0.01; done\",\"description\":\"Wait\"}\nreply through\n---\nreply again\n")
	if _, err := c.Send(t.Context(), busy, "wait"); err != nil {
		t.Fatal(err)
	}
	s.await(busy, "tool-call-requested", 1)
	if _, err := c.Send(t.Context(), busy, "queued"); err != nil {
		t.Fatal(err)
	}
	worker("reply hi\n")

	a := attach(t, s.env(), root)
	a.waitFor(t, barOf(root, "workers 2 (1) · scripted · context 100%"))
	a.mu.Lock()
	shown := a.shown
	a.mu.Unlock()
	// Only the counts: the conversation's own stream may still say it's connecting when the session list answers.
	counts := regexp.MustCompile(`workers [0-9]+( \([0-9]+\))?`)
	for _, text := range shown {
		for line := range strings.Lines(text) {
			if !strings.HasPrefix(line, "status: ") {
				continue
			}
			for _, got := range counts.FindAllString(line, -1) {
				if got != "workers 2 (1)" {
					t.Errorf("the counts showed %q before \"workers 2 (1)\"", got)
				}
			}
		}
	}
}

// limitTurns makes the fake claude's turns, each reporting both of the subscription's limits.
func (s *testServer) limitTurns(t *testing.T, used ...float64) {
	t.Helper()
	resets := time.Now().Add(time.Hour).Unix()
	var script strings.Builder
	for _, u := range used {
		window := fmt.Sprintf(`{"utilization":%v,"resetsAt":%d,"status":"allowed"}`, u, resets)
		fmt.Fprintf(&script, `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"seven_day","unifiedWindows":{"five_hour":%s,"seven_day":%s}},"session_id":""}`+"\n", window, window)
		script.WriteString(`{"type":"result","subtype":"success","is_error":false,"duration_api_ms":0,"num_turns":1,"result":"","stop_reason":"end_turn","session_id":"","total_cost_usd":0,"usage":{"input_tokens":0,"output_tokens":0},"modelUsage":{}}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(s.dir, "script.jsonl"), []byte(script.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNoLimitAndNoSessionCountShowWhateverTheServerReports(t *testing.T) {
	s := startWithFakeClaude(t)
	s.limitTurns(t, 0.42, 0.43)
	c := s.client()
	root := s.newSession(c, s.saveToken())
	asRoot := s.tokenOf(c, root)
	s.newSession(c, "reply hi\n")
	reporting, err := c.NewSession(t.Context(), api.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	turn := func(ended int) {
		t.Helper()
		if _, err := c.Send(t.Context(), reporting, "hi"); err != nil {
			t.Fatal(err)
		}
		s.await(reporting, "turn-ended", ended)
	}
	worker := func() string {
		t.Helper()
		id := s.newSession(asRoot, "reply hi\n")
		s.post(asRoot, "/sessions/"+id+"/unsubscribe")
		return id
	}
	open := attach(t, s.env(), root)
	open.waitFor(t, barOf(root, "scripted · context 100%"))

	turn(1)
	reported, cancel := context.WithTimeout(t.Context(), waitTimeout)
	defer cancel()
	c.Follow(reported, "/events?type=rate-limit-observed", 0, func(client.Event) error {
		cancel()
		return reported.Err()
	}, func(client.State, error) {})
	if reported.Err() != context.Canceled {
		t.Fatal("the server reported no limits, so the window had none to leave out")
	}
	first := worker()
	open.waitFor(t, barOf(root, "workers 1 · scripted · context 100%"))
	later := attach(t, s.env(), root)
	later.waitFor(t, barOf(root, "workers 1 · scripted · context 100%"))

	s.shutdown()
	s.start()
	c = s.client()
	turn(2)
	s.post(c, "/sessions/"+first+"/archive")
	open.waitFor(t, barOf(root, "scripted · context 100%"))

	for _, a := range []*attached{open, later} {
		if code, stderr := a.quit("ctrl+d"); code != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		a.mu.Lock()
		for _, text := range a.shown {
			for line := range strings.Lines(text) {
				if status, ok := strings.CutPrefix(line, "status: "); ok && (strings.Contains(status, "sessions") || strings.Contains(status, "5h") || strings.Contains(status, "week")) {
					t.Errorf("the status bar showed %q", status)
				}
			}
		}
		a.mu.Unlock()
		rows := strings.Split(ansi.Strip(a.model.View().Content), "\n")
		bar := strings.TrimSpace(rows[len(rows)-1])
		if !strings.HasSuffix(bar, "100%") || strings.Count(bar, "%") != 1 {
			t.Errorf("the drawn bar is %q", bar)
		}
	}
}
