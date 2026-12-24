package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"hark/client"
)

// A session's turn writes its token to a file, so the test can create sessions as that session.
func (s *testServer) tokenOf(c *client.Client, id string) *client.Client {
	s.t.Helper()
	if _, err := c.Send(s.t.Context(), id, "token"); err != nil {
		s.t.Fatal(err)
	}
	s.await(id, "turn-ended", 1)
	as, err := client.New(s.cfg.Socket, "test", readFile(s.t, filepath.Join(s.dir, id+".token")), "")
	if err != nil {
		s.t.Fatal(err)
	}
	return as
}

func (s *testServer) newSession(c *client.Client, script string) string {
	s.t.Helper()
	id, err := c.NewSession(s.t.Context(), client.NewSession{Title: "a worker", Runtime: "scripted", Script: script, Cwd: s.dir})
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

func TestTheStatusBarCountsWorkersAndSessionsLive(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	token := "bash {\"command\":\"printf %s \\\"$HARK_SESSION_TOKEN\\\" > \\\"" + s.dir + "/$HARK_SESSION_ID.token\\\"\",\"description\":\"Save the token\"}\nreply saved\n"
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
	busy := s.newSession(asRoot, gate("busy"))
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
	running2 := s.newSession(c, gate("running2"))
	if _, err := c.Send(t.Context(), running2, "wait"); err != nil {
		t.Fatal(err)
	}
	s.await(running2, "tool-call-requested", 1)
	idle := s.newSession(c, "reply hi\n")
	s.newSession(c, "reply hi\n")
	s.post(c, "/sessions/"+s.newSession(c, "reply hi\n")+"/archive")

	a := attach(t, s.env(), root)
	a.waitFor(t, "status: sessions 5 (3)   workers 3 (1) · scripted · context 100%")

	open("busy")
	s.await(busy, "turn-ended", 1)
	a.waitFor(t, "status: sessions 5 (2)   workers 3 · scripted · context 100%")

	open("running")
	s.post(c, "/sessions/"+running2+"/kill")
	a.waitFor(t, "status: sessions 5   workers 3 · scripted · context 100%")

	s.post(c, "/sessions/"+worker+"/archive")
	s.post(c, "/sessions/"+idle+"/archive")
	a.waitFor(t, "status: sessions 4   workers 1 · scripted · context 100%")
}

func TestTheCountsAppearOnceAlreadyRight(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	for range 15 {
		id := s.newSession(c, "reply hi\n")
		if _, err := c.Send(t.Context(), id, "hi"); err != nil {
			t.Fatal(err)
		}
		s.await(id, "turn-ended", 1)
		s.post(c, "/sessions/"+id+"/archive")
	}
	busy := s.newSession(c, "bash {\"command\":\"while [ ! -e '"+filepath.Join(s.dir, "go")+"' ]; do sleep 0.01; done\",\"description\":\"Wait\"}\nreply through\n---\nreply again\n")
	if _, err := c.Send(t.Context(), busy, "wait"); err != nil {
		t.Fatal(err)
	}
	s.await(busy, "tool-call-requested", 1)
	if _, err := c.Send(t.Context(), busy, "queued"); err != nil {
		t.Fatal(err)
	}
	idle := s.newSession(c, "reply hi\n")

	a := attach(t, s.env(), idle)
	const want = "status: sessions 2 (1)   scripted · context 100%"
	a.waitFor(t, want)
	a.mu.Lock()
	shown := a.shown
	a.mu.Unlock()
	// Only the counts: the conversation's own stream may still say it's connecting when the session list answers.
	counts := regexp.MustCompile(`(workers|sessions) [0-9]+( \([0-9]+\))?`)
	for _, text := range shown {
		for line := range strings.Lines(text) {
			if !strings.HasPrefix(line, "status: ") {
				continue
			}
			for _, got := range counts.FindAllString(line, -1) {
				if got != "sessions 2 (1)" {
					t.Errorf("the counts showed %q before \"sessions 2 (1)\"", got)
				}
			}
		}
	}
}
