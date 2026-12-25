package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"hark/client"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/server"
)

// Generous, because a stress run under -race slows everything down; a passing wait returns at once.
const waitTimeout = 30 * time.Second

type testServer struct {
	t       *testing.T
	dir     string
	cfg     server.Config
	address string
	token   string
	stop    context.CancelFunc
	stopped chan struct{}
	err     error
}

// A short directory keeps the socket path under 100 bytes.
func startServer(t *testing.T, tcp bool) *testServer {
	t.Helper()
	dir, err := os.MkdirTemp("", "ha")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Mkdir(filepath.Join(dir, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &testServer{t: t, dir: dir, cfg: servertest.Config(dir, harktest.IDs(), harktest.Clock())}
	s.address = s.cfg.Socket
	if len(s.address) >= 100 {
		t.Fatalf("socket path %s is 100 bytes or more; set TMPDIR to a shorter directory", s.address)
	}
	if tcp {
		s.token = "server-secret"
		s.cfg.ServerToken = s.token
	}
	s.start()
	t.Cleanup(s.shutdown)
	return s
}

func (s *testServer) start() {
	s.t.Helper()
	if s.cfg.ServerToken != "" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			s.t.Fatal(err)
		}
		s.cfg.Listener = listener
		s.address = "http://" + listener.Addr().String()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stop, s.stopped = cancel, make(chan struct{})
	go func(stopped chan struct{}) {
		s.err = server.Run(ctx, s.cfg)
		close(stopped)
	}(s.stopped)
	if err := servertest.WaitReady(s.cfg.Socket, s.stopped); err != nil {
		s.t.Fatal(err)
	}
}

func (s *testServer) shutdown() {
	if s.stopped == nil {
		return
	}
	s.stop()
	<-s.stopped
	s.stopped = nil
	if s.err != nil {
		s.t.Errorf("server: %v", s.err)
	}
}

func (s *testServer) env() map[string]string {
	return map[string]string{"HARK_SERVER": s.address, "HARK_SERVER_TOKEN": s.token}
}

func (s *testServer) client() *client.Client {
	s.t.Helper()
	c, err := client.New(s.cfg.Socket, "test", "", "")
	if err != nil {
		s.t.Fatal(err)
	}
	return c
}

func (s *testServer) script(text string) string {
	s.t.Helper()
	path := filepath.Join(s.dir, "script.txt")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
	return path
}

func (s *testServer) await(id, name string, n int) []client.Event {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()
	var found []client.Event
	done := errors.New("done")
	err := s.client().Follow(ctx, "/sessions/"+id+"/events", 0, func(e client.Event) error {
		if e.Name() == name {
			found = append(found, e)
		}
		if len(found) >= n {
			return done
		}
		return nil
	}, func(client.State, error) {})
	if !errors.Is(err, done) {
		s.t.Fatalf("session %s has %d %s events, want %d: %v", id, len(found), name, n, err)
	}
	return found
}

type screen struct {
	mu      sync.Mutex
	text    string
	shown   []string
	changed chan struct{}
}

func (s *screen) publish(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text = text
	s.shown = append(s.shown, text)
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *screen) wait(t *testing.T, what string, ok func(string) bool) string {
	t.Helper()
	timeout := time.After(waitTimeout)
	for {
		s.mu.Lock()
		text, changed := s.text, s.changed
		s.mu.Unlock()
		if ok(text) {
			return text
		}
		select {
		case <-changed:
		case <-timeout:
			t.Fatalf("no %s after %s; the screen:\n%s", what, waitTimeout, text)
		}
	}
}

func (s *screen) waitFor(t *testing.T, want ...string) string {
	t.Helper()
	return s.wait(t, strings.Join(want, ", "), func(text string) bool {
		for _, w := range want {
			if !strings.Contains(text, w) {
				return false
			}
		}
		return true
	})
}

type attached struct {
	*screen
	t      *testing.T
	tm     *teatest.TestModel
	model  *model
	server *client.Client
	code   chan int
	stderr *strings.Builder
}

func attach(t *testing.T, env map[string]string, args ...string) *attached {
	t.Helper()
	return attachWith(t, env, nil, args...)
}

// attachWith runs hark tui with a clipboard that holds an image, or none when paster is nil.
func attachWith(t *testing.T, env map[string]string, paster func() ([]byte, error), args ...string) *attached {
	t.Helper()
	a := &attached{screen: &screen{changed: make(chan struct{})}, t: t, code: make(chan int, 1), stderr: &strings.Builder{}}
	var err error
	if a.server, err = client.New(env["HARK_SERVER"], "test", "", env["HARK_SERVER_TOKEN"]); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	go func() {
		a.code <- run(args, environment{
			getenv:   func(name string) string { return env[name] },
			stdout:   &strings.Builder{},
			stderr:   a.stderr,
			terminal: true,
			timeout:  requestTimeout,
			run: func(m *model) error {
				m.observe = a.publish
				m.timeout = waitTimeout
				m.styles.clock.zone = time.UTC
				if paster != nil {
					m.paster = paster
				}
				a.model = m
				a.tm = teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 30))
				close(started)
				a.tm.WaitFinished(t)
				return nil
			},
		})
	}()
	select {
	case <-started:
	case code := <-a.code:
		t.Fatalf("hark tui exited with %d before it started: %s", code, a.stderr)
	case <-time.After(waitTimeout):
		t.Fatalf("hark tui didn't start")
	}
	t.Cleanup(func() {
		select {
		case <-a.code:
			return
		default:
		}
		a.key("ctrl+c")
		select {
		case <-a.code:
		case <-time.After(waitTimeout):
			t.Error("hark tui didn't quit on Ctrl-C")
			a.tm.GetProgram().Kill()
			<-a.code
		}
	})
	return a
}

func (a *attached) typeLine(text string) {
	a.tm.Type(text)
	a.key("enter")
}

func (a *attached) key(name string) {
	keys := map[string]tea.KeyPressMsg{
		"enter":  {Code: tea.KeyEnter},
		"esc":    {Code: tea.KeyEscape},
		"ctrl+c": {Code: 'c', Mod: tea.ModCtrl},
		"ctrl+d": {Code: 'd', Mod: tea.ModCtrl},
		"ctrl+v": {Code: 'v', Mod: tea.ModCtrl},
	}
	k, ok := keys[name]
	if !ok {
		a.t.Fatalf("no key %s", name)
	}
	a.tm.Send(k)
}

func (a *attached) quit(key string) (int, string) {
	a.t.Helper()
	a.key(key)
	select {
	case code := <-a.code:
		a.code <- code
		return code, a.stderr.String()
	case <-time.After(waitTimeout):
		a.t.Fatalf("hark tui didn't quit")
		return 0, ""
	}
}

// id is the server's one top-level session, once the first message created it.
func (a *attached) id() string {
	a.t.Helper()
	for deadline := time.Now().Add(waitTimeout); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		list, err := a.server.Sessions(a.t.Context())
		if err != nil {
			a.t.Fatal(err)
		}
		list = slices.DeleteFunc(list, func(l client.Listed) bool { return l.SpawnedBy != "none" })
		if len(list) == 1 {
			return list[0].SessionID
		}
	}
	a.t.Fatal("the server doesn't have one top-level session")
	return ""
}

func TestAttachStartsASessionAndTalksToIt(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	script := s.script("reply hi there\n---\nbash {\"command\":\"seq 1 8; echo oops >&2; exit 3\",\"description\":\"Count to 8 and fail\"}\nreply done\n")
	a := attach(t, s.env(), "--runtime", "scripted", "--script", script, "--cwd", s.dir)
	a.waitFor(t, "status: new session")

	a.typeLine("hello")
	text := a.waitFor(t, "you: hello", "hi there", "· 5s · 4 tok/s · ↑ 110 · ↓ 20", "status: sessions 1   scripted · context 100%")
	if strings.Contains(text, a.id()) {
		t.Errorf("the session ID is on the screen:\n%s", text)
	}
	if strings.Count(text, "you: hello") != 1 || strings.Contains(text, "sending") {
		t.Errorf("the message isn't shown exactly once:\n%s", text)
	}

	a.typeLine("run it")
	text = a.waitFor(t, "you: run it\n✗ Count to 8 and fail\n● done\n· 7s · 3.3 tok/s · ↑ 110 · ↓ 20")
	if strings.Contains(text, "exit") || strings.Contains(text, "oops") {
		t.Errorf("the call's exit code or output is shown:\n%s", text)
	}

	code, stderr := a.quit("ctrl+d")
	if want := "session 00000000-0000-7000-8000-000000000001 keeps running; reattach with: hark tui 00000000-0000-7000-8000-000000000001\n"; code != 0 || stderr != want {
		t.Errorf("exit %d, stderr %q; want 0 and %q", code, stderr, want)
	}
	session, err := s.client().Session(t.Context(), "00000000-0000-7000-8000-000000000001")
	if err != nil || session.Status != "idle" || session.Cwd != s.dir || session.SpawnedBy != "none" {
		t.Errorf("after quitting: %+v, %v", session, err)
	}
	received := s.await("00000000-0000-7000-8000-000000000001", "message-received", 1)
	if got := string(received[0].Metadata); got != `{"actor":"user","client":"hark-tui"}` {
		t.Errorf("metadata %s", got)
	}
}

func TestAttachReplaysHistoryThenFollowsAndQueuesWhileBusy(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	gate := filepath.Join(s.dir, "go")
	script := s.script("reply first reply\n---\nbash {\"command\":\"while [ ! -e '" + gate + "' ]; do sleep 0.01; done\",\"description\":\"Wait for the gate file\"}\nreply second reply\n---\nreply-input\n")
	c := s.client()
	id, err := c.NewSession(t.Context(), client.NewSession{Runtime: "scripted", Script: readFile(t, script), Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(t.Context(), id, "one"); err != nil {
		t.Fatal(err)
	}
	s.await(id, "turn-ended", 1)
	if _, err := c.Send(t.Context(), id, "two"); err != nil {
		t.Fatal(err)
	}
	s.await(id, "tool-call-requested", 1)

	env := s.env()
	env["HARK_CLIENT"] = "my-terminal"
	env["HARK_SESSION_TOKEN"] = "not-a-token"
	a := attach(t, env, id)
	a.waitFor(t, "you: one\n● first reply\n· 5s · 4 tok/s · ↑ 110 · ↓ 20\nyou: two\n⠋ Wait for the gate file\n", "status: sessions 1 (1)   scripted · context 100%")

	a.typeLine("three")
	a.waitFor(t, "you: three (queued)")
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	text := a.wait(t, "the queued message's turn", func(text string) bool {
		return strings.Contains(text, "● second reply\n· 8s · 3.3 tok/s · ↑ 110 · ↓ 20\nyou: three\n● user: three\n· 4s · 5 tok/s · ↑ 110 · ↓ 20")
	})
	if strings.Count(text, "you: one") != 1 || strings.Count(text, "first reply") != 1 {
		t.Errorf("history is shown more than once:\n%s", text)
	}
	received := s.await(id, "message-received", 3)
	if got := string(received[2].Metadata); got != `{"actor":"user","client":"my-terminal"}` {
		t.Errorf("metadata %s", got)
	}
}

func TestAClientEventAppendedWhileAttachedPassesThroughTheLiveStream(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	a := attach(t, s.env(), "--runtime", "scripted", "--script", s.script("reply first reply\n---\nreply-input\n"), "--cwd", s.dir)
	a.waitFor(t, "status: new session")
	a.typeLine("one")
	a.waitFor(t, "first reply\n· ")

	c := s.client()
	if _, err := c.Call(t.Context(), "POST", "/sessions/"+a.id()+"/events", map[string]any{"type": "client:recap", "payload": map[string]string{"text": "a recap"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(t.Context(), a.id(), "two"); err != nil {
		t.Fatal(err)
	}

	text := a.waitFor(t, "user: two\n· ", "status: sessions 1   scripted · context 100%")
	for _, absent := range []string{"a recap", "offline", "reconnecting", "disconnected"} {
		if strings.Contains(text, absent) {
			t.Errorf("%q is on the screen:\n%s", absent, text)
		}
	}
	if got := s.await(a.id(), "client:recap", 1); string(got[0].Data) != `{"sessionId":"`+a.id()+`","payload":{"text":"a recap"}}` {
		t.Errorf("stored %s", got[0].Data)
	}
}

func TestAttachShowsAPastRunOfCallsAsOneLine(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	script := s.script("bash {\"command\":\"true\",\"description\":\"Do one\"}\nbash {\"command\":\"false\",\"description\":\"Do two\"}\nbash {\"command\":\"true\",\"description\":\"Do three\"}\nreply done\n")
	c := s.client()
	id, err := c.NewSession(t.Context(), client.NewSession{Runtime: "scripted", Script: readFile(t, script), Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(t.Context(), id, "go"); err != nil {
		t.Fatal(err)
	}
	s.await(id, "turn-ended", 1)
	a := attach(t, s.env(), id)
	if text := a.waitFor(t, "you: go\n≡ Ran 3 commands\n● done\n· 11s · 2.5 tok/s · ↑ 110 · ↓ 20\n", "status: sessions 1   scripted · context 100%"); strings.Contains(text, "Do ") {
		t.Errorf("a folded call still shows:\n%s", text)
	}
}

func TestARenameWhileAttachedRetitlesTheWindow(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	cwd := filepath.Join(s.dir, "acme", "main")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), "--runtime", "scripted", "--script", s.script("reply hi\n"), "--cwd", cwd)
	var output bytes.Buffer
	waitForTitle := func(title string) {
		t.Helper()
		teatest.WaitFor(t, io.TeeReader(a.tm.Output(), &output), func([]byte) bool {
			return bytes.Contains(output.Bytes(), []byte(ansi.SetWindowTitle(title)))
		}, teatest.WithDuration(waitTimeout))
	}
	waitForTitle("[acme] New session")
	a.typeLine("hello")
	for _, title := range []string{"Fix login", "Fix logout"} {
		if _, err := s.client().Call(t.Context(), "POST", "/sessions/"+a.id()+"/title", map[string]string{"title": title}); err != nil {
			t.Fatal(err)
		}
		waitForTitle("[acme] " + title)
	}
}

func TestEscInterruptsTheRunningTurn(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	a := attach(t, s.env(), "--runtime", "scripted", "--script", s.script("bash {\"command\":\"sleep 30\",\"description\":\"Sleep for 30 seconds\"}\nreply never\n"), "--cwd", s.dir)
	a.waitFor(t, "status: new session")
	a.typeLine("sleep")
	if text := a.waitFor(t, "⠋ Sleep for 30 seconds\n", "status: sessions 1 (1)   scripted · context 100%"); strings.Contains(text, "running…") {
		t.Errorf("a running call shows running…:\n%s", text)
	}
	a.key("esc")
	text := a.waitFor(t, "✗ Sleep for 30 seconds\n· interrupted by you", "status: sessions 1   scripted · context 100%")
	if strings.Contains(text, "never") {
		t.Errorf("the turn went on:\n%s", text)
	}
}

func TestAttachReconnectsAfterARestartWithoutLosingOrRepeatingEvents(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	gate := filepath.Join(s.dir, "go")
	script := s.script("reply first reply\n---\nbash {\"command\":\"while [ ! -e '" + gate + "' ]; do sleep 0.01; done\",\"description\":\"Wait for the gate file\"}\nreply never\n---\nreply-input\n")
	a := attach(t, s.env(), "--runtime", "scripted", "--script", script, "--cwd", s.dir)
	a.waitFor(t, "status: new session")
	a.typeLine("one")
	a.waitFor(t, "first reply\n· 5s · 4 tok/s · ↑ 110 · ↓ 20")
	a.typeLine("two")
	a.waitFor(t, "⠋ Wait for the gate file\n")

	s.shutdown()
	a.waitFor(t, "sessions 1 (1) · offline   scripted", "alert: reconnecting: ")
	s.start()
	a.waitFor(t, "✗ Wait for the gate file\n", "✗ failed · ", "s\n  the server stopped during the turn", "status: sessions 1   scripted · context 100%")
	a.typeLine("three")
	text := a.waitFor(t, "you: three\n", "user: three\n· ")
	if strings.Contains(text, "never") {
		t.Errorf("the turn went on after the server stopped:\n%s", text)
	}
	for _, once := range []string{"you: one", "first reply", "you: two", "Wait for the gate file", "failed"} {
		if n := strings.Count(text, once); n != 1 {
			t.Errorf("%q is shown %d times:\n%s", once, n, text)
		}
	}
}

func TestAMessageTheServerRefusesShowsAsNotSent(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	a := attach(t, s.env(), "--runtime", "scripted", "--script", s.script("reply hi\n"), "--cwd", s.dir)
	a.waitFor(t, "status: new session")
	a.typeLine("hello")
	a.waitFor(t, "● hi\n· ")
	if _, err := s.client().Call(t.Context(), "POST", "/sessions/"+a.id()+"/kill", nil); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, "· session killed by user (test)", "status: sessions 1 · killed   scripted")
	a.typeLine("anyone?")
	a.waitFor(t, "you: anyone? (not sent: ")
	code, stderr := a.quit("ctrl+c")
	if code != 0 || stderr != "" {
		t.Errorf("exit %d, stderr %q; want 0 and nothing, since the session is gone", code, stderr)
	}
}

func TestAttachRendersARepliesMarkdownButNotItsBashOutput(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	if err := os.WriteFile(filepath.Join(s.dir, "reply.md"), []byte("## Plan\n\n**Bold** and `code`:\n\n1. one\n2. two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), "--runtime", "scripted", "--script", s.script("bash {\"command\":\"cat reply.md\",\"description\":\"Show the reply\"}\nreply-stdout\n"), "--cwd", s.dir)
	a.waitFor(t, "status: new session")
	a.typeLine("plan")
	a.waitFor(t, "✓ Show the reply\n● Plan\n\n  Bold and code:\n\n  1. one\n  2. two\n· 7s · 3.3 tok/s · ↑ 110 · ↓ 20")
}

func TestAttachOverTCPUsesTheServersHomeAndToken(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	a := attach(t, s.env(), "--runtime", "scripted", "--script", s.script("reply over tcp\n"))
	a.waitFor(t, "status: new session")
	a.typeLine("hi")
	a.waitFor(t, "you: hi\n● over tcp\n· 5s · 4 tok/s · ↑ 110 · ↓ 20")
	// The notice lasts 4 seconds, and the count comes on a stream of its own, maybe later than that.
	a.waitFor(t, "status: sessions 1   ")
	a.tm.Send(tea.MouseClickMsg{X: 0, Y: 1, Button: tea.MouseLeft})
	a.tm.Send(tea.MouseMotionMsg{X: 6, Y: 1, Button: tea.MouseLeft})
	a.tm.Send(tea.MouseReleaseMsg{X: 6, Y: 1, Button: tea.MouseLeft})
	a.waitFor(t, "status: [c]opy · [q]uote")
	a.tm.Send(tea.KeyPressMsg{Code: 'c', Text: "c"})
	a.waitFor(t, "status: copied")
	session, err := s.client().Session(t.Context(), a.id())
	if err != nil || session.Cwd != s.cfg.Home || session.Home != s.cfg.Home {
		t.Errorf("cwd %q, home %q, %v; want the server's home %s for both", session.Cwd, session.Home, err, s.cfg.Home)
	}
}

func TestAttachRefusesBeforeOpeningTheScreen(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	latin1 := filepath.Join(s.dir, "latin1.md")
	if err := os.WriteFile(latin1, []byte("caf\xe9"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		args     []string
		env      map[string]string
		terminal bool
		code     int
		stderr   string
	}{
		{"flags with an ID", []string{"00000000-0000-7000-8000-000000000001", "--model", "x"}, s.env(), true, 2, "error: the flags are for a new session; give either flags or an ID\n\nhark tui: "},
		{"two IDs", []string{"a", "b"}, s.env(), true, 2, "error: want at most one session ID, got 2 arguments\n"},
		{"an unknown flag", []string{"--nope"}, s.env(), true, 2, "error: flag provided but not defined: -nope\n"},
		{"no terminal", nil, s.env(), false, 1, "error: hark tui needs a terminal\n"},
		{"an unknown session", []string{"00000000-0000-7000-8000-000000000009"}, s.env(), true, 1, "error: session 00000000-0000-7000-8000-000000000009 not found\n"},
		{"a wrong token", nil, map[string]string{"HARK_SERVER": s.address, "HARK_SERVER_TOKEN": "wrong"}, true, 1, "error: invalid HARK_SERVER_TOKEN\n"},
		{"an unreadable system file", []string{"--system", filepath.Join(s.dir, "none.md")}, s.env(), true, 1, "error: open " + s.dir + "/none.md: no such file or directory\n"},
		{"an unreadable script", []string{"--runtime", "scripted", "--script", filepath.Join(s.dir, "none.txt")}, s.env(), true, 1, "error: open " + s.dir + "/none.txt: no such file or directory\n"},
		{"a system file that isn't UTF-8", []string{"--system", latin1}, s.env(), true, 1, "error: " + latin1 + " is not UTF-8 text\n"},
		{"a script that isn't UTF-8", []string{"--runtime", "scripted", "--script", latin1}, s.env(), true, 1, "error: " + latin1 + " is not UTF-8 text\n"},
		{"a missing cwd", []string{"--cwd", filepath.Join(s.dir, "none")}, s.env(), true, 1, "error: cwd " + s.dir + "/none does not exist\n"},
		{"a title that is too long", []string{"--title", strings.Repeat("x", 201)}, s.env(), true, 1, "error: a title is at most 200 characters\n"},
		{"a title of two lines", []string{"--title", "one\ntwo"}, s.env(), true, 1, "error: a title is one line, with no control characters\n"},
		{"a blank model", []string{"--model", " "}, s.env(), true, 1, "error: invalid model name \" \": want "},
		{"a model with a space", []string{"--model", "two words"}, s.env(), true, 1, "error: invalid model name \"two words\": want "},
		{"a wrong effort", []string{"--effort", "turbo"}, s.env(), true, 1, "error: invalid effort \"turbo\": want one of "},
		{"no server", nil, map[string]string{"HARK_SERVER": filepath.Join(s.dir, "none.sock")}, true, 1, "error: no hark server at "},
	} {
		t.Run(test.name, func(t *testing.T) {
			var stderr strings.Builder
			code := run(test.args, environment{
				getenv:   func(name string) string { return test.env[name] },
				stdout:   &strings.Builder{},
				stderr:   &stderr,
				terminal: test.terminal,
				timeout:  requestTimeout,
				run: func(*model) error {
					t.Error("the screen opened")
					return nil
				},
			})
			if code != test.code || !strings.HasPrefix(stderr.String(), test.stderr) {
				t.Errorf("exit %d, stderr %q; want %d and %q", code, stderr.String(), test.code, test.stderr)
			}
		})
	}
	sessions, err := s.client().Call(t.Context(), "GET", "/sessions", nil)
	if err != nil || string(sessions) != "[]\n" {
		t.Errorf("sessions %s, %v; want none", sessions, err)
	}
}

func TestAServerThatNeverAnswersEndsTheStart(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	env := map[string]string{"HARK_SERVER": "http://" + listener.Addr().String()}
	for name, args := range map[string][]string{"a new session": nil, "an ID": {"00000000-0000-7000-8000-000000000001"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stderr strings.Builder
			code := make(chan int, 1)
			go func() {
				code <- run(args, environment{
					getenv:   func(name string) string { return env[name] },
					stdout:   &strings.Builder{},
					stderr:   &stderr,
					terminal: true,
					timeout:  50 * time.Millisecond,
					run: func(*model) error {
						t.Error("the screen opened")
						return nil
					},
				})
			}()
			select {
			case code := <-code:
				if code != 1 || stderr.String() != "error: no answer from the server\n" {
					t.Errorf("exit %d, stderr %q", code, stderr.String())
				}
			case <-time.After(waitTimeout):
				t.Fatal("hark tui still waits for the server")
			}
		})
	}
}

func TestHelpPrintsTheUsageWithEveryKey(t *testing.T) {
	var stdout strings.Builder
	code := run([]string{"--help"}, environment{getenv: func(string) string { return "" }, stdout: &stdout, stderr: &stdout})
	if code != 0 || !strings.HasPrefix(stdout.String(), "hark tui: ") {
		t.Errorf("exit %d, %q", code, stdout.String())
	}
	for _, key := range []string{"Enter", "Shift-Enter, Alt-Enter, Ctrl-J", "Ctrl-R", "Esc", "PgUp, PgDn, the mouse wheel", "End (empty input), Ctrl-End", "drag with the mouse", "Ctrl-C, Ctrl-D"} {
		if !strings.Contains(stdout.String(), "\n  "+key+" ") && !strings.Contains(stdout.String(), "\n  "+key+"\n") {
			t.Errorf("the usage doesn't list %s:\n%s", key, stdout.String())
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestASubagentsNoticeNamesItByItsTitle(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	token, gate := filepath.Join(s.dir, "token"), filepath.Join(s.dir, "spawned")
	script := s.script("bash {\"command\":\"printf %s \\\"$HARK_SESSION_TOKEN\\\" > '" + token + "'; while [ ! -e '" + gate + "' ]; do sleep 0.01; done\",\"description\":\"Wait for the child\"}\nreply waiting\n---\nreply noted\n")
	a := attach(t, s.env(), "--runtime", "scripted", "--script", script, "--cwd", s.dir)
	a.typeLine("spawn")
	s.await(a.id(), "tool-call-requested", 1)
	var secret []byte
	for deadline := time.Now().Add(waitTimeout); len(secret) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		secret, _ = os.ReadFile(token)
	}
	parent, err := client.New(s.cfg.Socket, "", string(secret), "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := parent.NewSession(t.Context(), client.NewSession{Title: "builder", Runtime: "scripted", Script: "reply ok\n", Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.client().Send(t.Context(), child, "go"); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, `Subagent "builder" turn finished`, "● noted")

	// What a session writes in a notice's shape, as hark message send does, is shown as written.
	const written = `{"type":"turn-ended.v1","reason":"completed","errors":[]}`
	if _, err := parent.Send(t.Context(), child, written); err != nil {
		t.Fatal(err)
	}
	b := attach(t, s.env(), child)
	b.waitFor(t, "Session "+a.id()+": "+written)
}

func TestAPastedImageReachesTheAgentAndShowsInTheHistoryAfterARestart(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	script := s.script("reply-input\n")
	shot := picture(t, 30, 20, color.RGBA{0, 128, 255, 255})
	a := attachWith(t, s.env(), func() ([]byte, error) { return shot, nil }, "--runtime", "scripted", "--script", script, "--cwd", s.dir)
	a.waitFor(t, "status: new session")

	a.tm.Type("what is ")
	a.key("ctrl+v")
	a.waitFor(t, "pasted: [image 1]")
	a.key("enter")
	a.waitFor(t, "you: what is [image 1]", fmt.Sprintf("user: what is [image 1]\n  [image 1] image/png, %d bytes", len(shot)), "thumbnails: [image 1]")
	if code, _ := a.quit("ctrl+d"); code != 0 {
		t.Fatalf("exit %d", code)
	}

	again := attach(t, s.env(), a.id())
	again.waitFor(t, "you: what is [image 1]", "thumbnails: [image 1]")
}

// times are the times of your one-row messages and the turns' end lines as drawn, once hark tui has quit.
func (a *attached) times() (stamps, ends []string) {
	a.t.Helper()
	if code, stderr := a.quit("ctrl+d"); code != 0 {
		a.t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, line := range a.model.lines {
		row := ansi.Strip(line)
		if strings.HasPrefix(row, "█"+bandIcon) {
			fields := strings.Split(inside(row), "  ")
			stamps = append(stamps, strings.TrimSpace(fields[len(fields)-1]))
		}
		if end, ok := strings.CutPrefix(row, " "+doneGlyph+"  "); ok {
			ends = append(ends, end)
		}
	}
	return stamps, ends
}

func TestAReopenedSessionShowsItsOriginalTimesInTuiTomlsFormat(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	id, err := c.NewSession(t.Context(), client.NewSession{Runtime: "scripted", Script: "reply first\n---\nreply second\n", Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"one", "two"} {
		if _, err := c.Send(t.Context(), id, text); err != nil {
			t.Fatal(err)
		}
		s.await(id, "turn-ended", i+1)
	}
	recorded := func(name string) (times []time.Time) {
		for _, e := range s.await(id, name, 2) {
			at, err := time.Parse(time.RFC3339Nano, e.RecordedAt)
			if err != nil {
				t.Fatal(err)
			}
			times = append(times, at.UTC())
		}
		return times
	}
	received, ended := recorded("message-received"), recorded("turn-ended")

	config, path := writeConfig(t, "")
	env := s.env()
	env["XDG_CONFIG_HOME"] = config["XDG_CONFIG_HOME"]
	for _, test := range []struct{ file, layout string }{
		{"", "01/02/2006 · 3:04 PM"},
		{`time_format = "%Y-%m-%d %H:%M:%S"`, "2006-01-02 15:04:05"},
	} {
		if err := os.WriteFile(path, []byte(test.file), 0o600); err != nil {
			t.Fatal(err)
		}
		a := attach(t, env, id)
		a.waitFor(t, "you: one", "you: two", "● second\n· ")
		stamps, ends := a.times()
		if want := []string{received[0].Format(test.layout), received[1].Format(test.layout)}; !slices.Equal(stamps, want) {
			t.Errorf("with %q, the messages' times are %q, want %q", test.file, stamps, want)
		}
		if want := []string{ended[0].Format(test.layout) + " · ", ended[1].Format(test.layout) + " · "}; !slices.EqualFunc(ends, want, strings.HasPrefix) {
			t.Errorf("with %q, the turns' end lines start %q, want %q", test.file, ends, want)
		}
	}
}
