package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/david/hark/hark-api"
	"github.com/david/hark/hark-client/clienttest"
)

// startWithFakeClaude starts a server whose sessions on Claude Code get what the test puts in the file script.jsonl.
func startWithFakeClaude(t *testing.T) *testServer {
	t.Helper()
	s := newServer(t, false)
	s.options.Env = []string{"FAKE_CLAUDE_DIR=" + s.dir, "WORK=" + s.dir, "CLAUDE_CONFIG_DIR=" + filepath.Join(s.dir, "claude-config")}
	s.start()
	return s
}

func TestTheSameWindowFollowsASessionThroughACompaction(t *testing.T) {
	s := startWithFakeClaude(t)
	script := ""
	for _, name := range []string{"reply", "compact_manual", "wait_go", "reply_resumed"} {
		script += clienttest.Output(t, "claude", "fixture", name)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "script.jsonl"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	touch := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := s.client()
	id, err := c.NewSession(t.Context(), api.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), id)
	a.waitFor(t, barOf(id, "opus · context 100%"))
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
	s := startWithFakeClaude(t)
	reply := clienttest.Output(t, "claude", "fixture", "reply")
	if err := os.WriteFile(filepath.Join(s.dir, "script.jsonl"), []byte(reply+reply), 0o600); err != nil {
		t.Fatal(err)
	}
	c := s.client()
	id, err := c.NewSession(t.Context(), api.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), id)
	a.waitFor(t, barOf(id, "opus · context 100%"))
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
