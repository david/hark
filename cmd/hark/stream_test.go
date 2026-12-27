package main

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hark/client"
	"hark/client/clienttest"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/server"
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
	dir, err := os.MkdirTemp("", "hark")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	fake := filepath.Join(dir, "fake")
	var script []byte
	for _, name := range fixtures {
		data, err := os.ReadFile(filepath.Join("testdata/claude", name+".jsonl"))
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
	cfg := servertest.Config(dir, harktest.IDs(), time.Now)
	cfg.Env = append(os.Environ(), "FAKE_CLAUDE_DIR="+fake, "CLAUDE_CONFIG_DIR="+filepath.Join(fake, "claude-config"))
	serve(t, cfg)
	return cfg.Socket
}

func serve(t *testing.T, cfg server.Config) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := server.Run(ctx, cfg); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	if err := clienttest.WaitReady(cfg.Socket, stopped); err != nil {
		t.Fatal(err)
	}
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
	hark, err := exec.LookPath("hark")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(self)
	if err != nil {
		t.Fatal(err)
	}
	// The server starts the hark-claude next to its hark, and the test's runs the claude next to itself.
	for _, name := range []string{"hark-claude", "claude"} {
		program := filepath.Join(filepath.Dir(hark), name)
		got, err := os.Stat(program)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(got, want) && got.Size() != want.Size() {
			t.Errorf("%s is not the test binary, so it may be the real one", program)
		}
	}
	if cfg := servertest.Config(t.TempDir(), harktest.IDs(), time.Now); cfg.HarkPath != hark {
		t.Errorf("the test server's hark is %s, want %s", cfg.HarkPath, hark)
	}
}
