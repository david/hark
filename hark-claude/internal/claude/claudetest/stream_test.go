package claudetest_test

import (
	"context"
	"debug/buildinfo"
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/david/hark/hark-claude/internal/claude/claudetest"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/clienttest"
)

func startWithFakeClaude(t *testing.T, fixtures ...string) *client.Client {
	t.Helper()
	c, err := client.New(serveFakeClaude(t, fixtures...), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// serveFakeClaude returns the server's socket.
func serveFakeClaude(t *testing.T, fixtures ...string) string {
	t.Helper()
	s := clienttest.New(t, clienttest.Dir(t))
	fake := filepath.Join(s.Dir, "fake")
	var script []byte
	for _, name := range fixtures {
		data, err := claudetest.Fixture(name)
		if err != nil {
			t.Fatal(err)
		}
		script = append(script, data...)
	}
	if err := os.MkdirAll(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fake, "script.jsonl"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(clienttest.Options{Clock: clienttest.RealClock, Env: []string{"FAKE_CLAUDE_DIR=" + fake, "CLAUDE_CONFIG_DIR=" + filepath.Join(fake, "claude-config")}}); err != nil {
		t.Fatal(err)
	}
	return s.Socket
}

func TestAStreamedReplyArrivesAsFewTextEventsWhileClaudeIsWriting(t *testing.T) {
	c := startWithFakeClaude(t, "stream")
	ctx := t.Context()
	if _, err := c.Call(ctx, http.MethodPost, "/sessions", map[string]string{"cwd": t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	session := "00000000-0000-7000-8000-000000000001"
	if _, err := c.Call(ctx, http.MethodPost, "/sessions/"+session+"/messages", map[string]string{"text": "go"}); err != nil {
		t.Fatal(err)
	}

	var texts []string
	var firstText, completed time.Time
	follow, stop := context.WithCancel(ctx)
	defer stop()
	err := c.Stream(follow, "/sessions/"+session+"/events?follow=1", func(frame client.Frame) error {
		var event struct {
			Type string `json:"type"`
			Data struct {
				Text string `json:"text"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(frame.Data), &event); err != nil {
			return err
		}
		switch event.Type {
		case "assistant-text-appended.v1":
			if firstText.IsZero() {
				firstText = time.Now()
			}
			texts = append(texts, event.Data.Text)
		case "assistant-message-completed.v1":
			completed = time.Now()
		case "turn-ended.v1":
			stop()
		}
		return nil
	})
	if err != nil && follow.Err() == nil {
		t.Fatal(err)
	}

	if got := strings.Join(texts, ""); got != strings.Repeat("x", 2000) {
		t.Fatalf("the reply has %d characters, want 2000 x", len(got))
	}
	if firstText.IsZero() || !firstText.Before(completed.Add(-50*time.Millisecond)) {
		t.Errorf("the first text arrived at %v, the completion at %v: want text while claude was still writing", firstText, completed)
	}
	// At most one event per 150ms flush interval while it streamed, plus one at the block's end.
	if limit := int(completed.Sub(firstText)/(150*time.Millisecond)) + 2; len(texts) > limit || len(texts) < 2 {
		t.Errorf("got %d text events over %v, want 2 to %d", len(texts), completed.Sub(firstText), limit)
	}
}

func TestTheDefaultSuiteRunsOnlyTheFakeClaude(t *testing.T) {
	bin := clienttest.Bin(t)
	// The server starts the hark-claude next to its hark, and the test's runs the claude next to itself.
	for _, name := range []string{"hark-claude", "claude"} {
		program := filepath.Join(bin, name)
		info, err := buildinfo.ReadFile(program)
		if err != nil || !strings.HasSuffix(info.Path, "/claudetest/"+name) {
			t.Errorf("%s is not the tests' own program, so it may be the real one: %+v, %v", program, info, err)
		}
	}
	s := clienttest.New(t, clienttest.Dir(t))
	if err := s.Start(clienttest.Options{}); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(bin, "hark-server"); s.Hark != want {
		t.Errorf("the test server's hark-server is %s, want %s", s.Hark, want)
	}
}
