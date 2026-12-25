//go:build local || live

package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"hark/client"
	"hark/events"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/server"
)

var record = flag.Bool("record", false, "write what claude wrote in each test to testdata/claude/recorded")

// realClaude finds the installed claude, skipping the fake one testscript puts first on PATH.
func realClaude(t *testing.T) string {
	t.Helper()
	fakeDir := ""
	if hark, err := exec.LookPath("hark"); err == nil {
		fakeDir = filepath.Dir(hark)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == fakeDir {
			continue
		}
		path := filepath.Join(dir, "claude")
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	t.Fatal("claude is not installed")
	return ""
}

type realServer struct {
	t         *testing.T
	c         *client.Client
	dir       string
	tee       *lines
	restart   func()
	model     string
	configDir string
}

type lines struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.String()
}

// claudeSettings is the hark.toml that has hark-claude-compact launch the same claude as the server.
func claudeSettings(path string, env []string) string {
	settings := fmt.Sprintf("[claude]\npath = %q\n[claude.env]\n", path)
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		settings += fmt.Sprintf("%s = %q\n", name, value)
	}
	return settings
}

func startReal(t *testing.T, model string, env []string) *realServer {
	t.Helper()
	claude := realClaude(t)
	dir, err := os.MkdirTemp("", "hark")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	// The server's home, where the commands of hark run start.
	if err := os.Mkdir(filepath.Join(dir, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &realServer{t: t, dir: dir, tee: &lines{}, model: model}
	var cancel context.CancelFunc
	var stopped chan struct{}
	ids := harktest.IDs()
	start := func() {
		cfg := servertest.Config(dir, ids, time.Now)
		cfg.DefaultModel = mustModel(t, model)
		cfg.Claude.Path = claude
		cfg.ConfigFile = filepath.Join(dir, "hark.toml")
		if err := os.WriteFile(cfg.ConfigFile, []byte(claudeSettings(claude, env)), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg.Claude.Env = env
		// Claude keeps the transcripts of earlier runs, so an ID that repeats would find theirs.
		cfg.Claude.NewID = uuid.NewV4
		cfg.Claude.InterruptGrace = 0
		cfg.Claude.Tee = s.tee
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		stopped = make(chan struct{})
		go func() {
			defer close(stopped)
			if err := server.Run(ctx, cfg); err != nil {
				t.Error(err)
			}
		}()
		if err := servertest.WaitReady(cfg.Socket, stopped); err != nil {
			t.Fatal(err)
		}
		var err error
		if s.c, err = client.New(cfg.Socket, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	stop := func() {
		cancel()
		<-stopped
	}
	s.restart = func() { stop(); start() }
	start()
	t.Cleanup(func() {
		stop()
		if *record {
			s.save()
		}
	})
	return s
}

var (
	homePattern   = regexp.MustCompile(regexp.QuoteMeta(os.Getenv("HOME")))
	socketPattern = regexp.MustCompile(`/run/user/\d+/cc-socks/\d+\.sock`)
)

func (s *realServer) save() {
	var out []string
	for line := range strings.Lines(s.tee.String()) {
		var l struct {
			Type    string `json:"type"`
			Request struct {
				Subtype string `json:"subtype"`
				Message struct {
					Method string `json:"method"`
				} `json:"message"`
			} `json:"request"`
		}
		if json.Unmarshal([]byte(line), &l) != nil || l.Type == "control_response" {
			continue
		}
		if l.Type == "control_request" && (l.Request.Subtype != "mcp_message" || l.Request.Message.Method != "tools/call") {
			continue
		}
		line = strings.ReplaceAll(line, s.dir, "/w")
		line = socketPattern.ReplaceAllString(line, "/run/user/u/cc-socks/1.sock")
		line = homePattern.ReplaceAllString(line, "/home/u")
		out = append(out, strings.TrimRight(line, "\n"))
	}
	name := filepath.Join("testdata/claude/recorded", s.t.Name()+".jsonl")
	os.MkdirAll(filepath.Dir(name), 0o755)
	header := fmt.Sprintf("# Recorded by go test -tags local -record: %s, model %s.\n", s.t.Name(), s.model)
	if err := os.WriteFile(name, []byte(header+strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		s.t.Error(err)
	}
}

func (s *realServer) newSession() string {
	s.t.Helper()
	return s.newSessionWith("")
}

func (s *realServer) newSessionWith(system string) string {
	s.t.Helper()
	cwd := filepath.Join(s.dir, "work")
	os.MkdirAll(cwd, 0o700)
	body, err := s.c.Call(s.t.Context(), http.MethodPost, "/sessions", map[string]string{"cwd": cwd, "systemPrompt": system})
	if err != nil {
		s.t.Fatal(err)
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		s.t.Fatal(err)
	}
	return created.SessionID
}

func (s *realServer) send(session, text string) {
	s.t.Helper()
	if _, err := s.c.Call(s.t.Context(), http.MethodPost, "/sessions/"+session+"/messages", map[string]string{"text": text}); err != nil {
		s.t.Fatal(err)
	}
}

type storedEvent struct {
	Position int64          `json:"position"`
	Type     string         `json:"type"`
	Data     map[string]any `json:"data"`
}

func (s *realServer) events(session string) []storedEvent {
	s.t.Helper()
	var got []storedEvent
	err := s.c.Stream(s.t.Context(), "/sessions/"+session+"/events", func(f client.Frame) error {
		var e storedEvent
		if err := json.Unmarshal([]byte(f.Data), &e); err != nil {
			return err
		}
		got = append(got, e)
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func count(events []storedEvent, eventType string) int {
	n := 0
	for _, e := range events {
		if e.Type == eventType {
			n++
		}
	}
	return n
}

// await waits for the session's nth event of a type: a local model can take minutes to load.
func (s *realServer) await(session, eventType string, n int) []storedEvent {
	s.t.Helper()
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		if events := s.events(session); count(events, eventType) >= n {
			return events
		}
		time.Sleep(200 * time.Millisecond)
	}
	s.t.Fatalf("no %d %s events after 15 minutes", n, eventType)
	return nil
}

func (s *realServer) interrupt(session string) {
	s.t.Helper()
	if _, err := s.c.Call(s.t.Context(), http.MethodPost, "/sessions/"+session+"/interrupt", nil); err != nil {
		s.t.Fatal(err)
	}
}

func (s *realServer) lastReply(session string) string {
	s.t.Helper()
	body, err := s.c.Call(s.t.Context(), http.MethodGet, "/sessions/"+session+"/messages?last=1", nil)
	if err != nil {
		s.t.Fatal(err)
	}
	var reply struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		s.t.Fatal(err)
	}
	return reply.Text
}

// errModel marks a failure because the model didn't do what it was asked, which earns one more try.
var errModel = errors.New("the model did not do what it was asked")

func retry(t *testing.T, scenario func() error) {
	t.Helper()
	err := scenario()
	if errors.Is(err, errModel) {
		t.Logf("retrying: %v", err)
		err = scenario()
	}
	if err != nil {
		t.Fatal(err)
	}
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func assertReply(t *testing.T, events []storedEvent) {
	t.Helper()
	var ended map[string]any
	texts, completed := 0, 0
	for _, e := range events {
		switch e.Type {
		case "assistant-text-appended.v1":
			texts++
		case "assistant-message-completed.v1":
			completed++
			if id, _ := e.Data["runtimeMessageId"].(string); !uuidPattern.MatchString(id) {
				t.Errorf("runtimeMessageId %q is not a uuid", id)
			}
			for name, value := range e.Data["usage"].(map[string]any) {
				if n, _ := value.(float64); n < 0 {
					t.Errorf("usage %s is %v", name, n)
				}
			}
		case "turn-ended.v1":
			ended = e.Data
		}
	}
	if ended["reason"] != "completed" {
		t.Fatalf("the turn ended with %v", ended)
	}
	if texts < 1 || completed < 1 {
		t.Errorf("got %d text and %d completed events", texts, completed)
	}
}

func mustModel(t *testing.T, name string) events.ModelName {
	t.Helper()
	model, err := events.ParseModelName(name)
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func toolCalls(events []storedEvent) (requested, completed []map[string]any) {
	for _, e := range events {
		switch e.Type {
		case "tool-call-requested.v1":
			requested = append(requested, e.Data)
		case "tool-call-completed.v1":
			completed = append(completed, e.Data)
		}
	}
	return requested, completed
}
