package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hark/client"
)

func TestTheSameWindowFollowsASessionThroughACompaction(t *testing.T) {
	s := startServer(t, false)
	s.shutdown()
	s.cfg.ConfigFile = filepath.Join(s.dir, "hark.toml")
	s.start()
	t.Setenv("FAKE_CLAUDE_DIR", s.dir)
	t.Setenv("WORK", s.dir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(s.dir, "claude-config"))
	var script []byte
	for _, name := range []string{"reply", "compact_manual", "wait_go", "reply_resumed"} {
		data, err := os.ReadFile(filepath.Join("../hark/testdata/claude", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		script = append(script, data...)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "script.jsonl"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	touch := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := s.client()
	id, err := c.NewSession(t.Context(), client.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), id)
	a.waitFor(t, "sessions 1")
	a.typeLine("first question")
	s.await(id, "turn-ended", 1)
	if _, err := c.Compact(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	s.waitForCursor(t, "2")

	a.typeLine("second question")
	s.await(id, "tool-call-requested", 1)
	touch("compact-go")
	s.await(id, "context-replaced", 1)
	touch("go")
	s.await(id, "turn-ended", 2)
	a.waitFor(t, "context compacted")
	a.typeLine("third question")
	s.await(id, "turn-ended", 3)

	text := a.wait(t, "third reply", func(text string) bool {
		_, after, found := strings.Cut(text, "you: third question")
		return found && strings.Contains(after, "● ") && strings.Contains(after, "· ")
	})
	last := 0
	for _, want := range []string{"you: first question", "compacting context", "you: second question", "context compacted", "you: third question"} {
		if strings.Count(text, want) != 1 || strings.Index(text, want) < last {
			t.Errorf("%q isn't shown once and in order:\n%s", want, text)
		}
		last = strings.Index(text, want)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, shown := range a.shown {
		for _, hidden := range []string{"/compact", "being continued from a previous", "Compacted ", "conversation-", "full\nhistory"} {
			if strings.Contains(shown, hidden) {
				t.Fatalf("%q was shown:\n%s", hidden, shown)
			}
		}
	}
}

func TestTheWindowShowsAReplacedContextAndNoneOfTheTextsTheModelGets(t *testing.T) {
	s := startServer(t, false)
	t.Setenv("FAKE_CLAUDE_DIR", s.dir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(s.dir, "claude-config"))
	reply, err := os.ReadFile("../hark/testdata/claude/reply.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "script.jsonl"), append(reply, reply...), 0o600); err != nil {
		t.Fatal(err)
	}
	c := s.client()
	id, err := c.NewSession(t.Context(), client.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), id)
	a.waitFor(t, "sessions 1")
	a.typeLine("first question")
	s.await(id, "turn-ended", 1)
	if _, err := c.Call(t.Context(), http.MethodPost, "/sessions/"+id+"/context", map[string]any{"upTo": 1, "text": "SUMMARY"}); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, "· context replaced")
	a.typeLine("second question")
	s.await(id, "turn-ended", 2)
	a.wait(t, "second reply", func(text string) bool {
		_, after, found := strings.Cut(text, "you: second question")
		return found && strings.Contains(after, "● PELICAN")
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, shown := range a.shown {
		if strings.Contains(shown, "SUMMARY") || strings.Contains(shown, "conversation-") {
			t.Fatalf("what the model gets was shown:\n%s", shown)
		}
	}
}

// waitForCursor waits until the copy took its /compact, so that the script's next lines go to the next message.
func (s *testServer) waitForCursor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for time.Now().Before(deadline) {
		if data, _ := os.ReadFile(filepath.Join(s.dir, "cursor")); strings.TrimSpace(string(data)) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the fake claude's cursor never reached %s", want)
}
