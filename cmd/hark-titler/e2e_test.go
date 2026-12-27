package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/client"
	"hark/client/clienttest"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/server"
)

const waitTimeout = 30 * time.Second

const fakeLLM = `#!/bin/sh
d=$(dirname "$0")
n=$(( $(cat "$d/count" 2>/dev/null || echo 0) + 1 ))
echo $n > "$d/count"
cat > "$d/prompt.$n"
if [ -f "$d/title" ]; then cat "$d/title"; else printf '\n  "Title %s."\nmore\n' $n; fi
`

type harness struct {
	env    map[string]string
	t      *testing.T
	dir    string
	socket string
	c      *client.Client
	titler *running
}

type running struct {
	cancel context.CancelFunc
	code   chan int
	stdout *buffer
	stderr *buffer
}

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": servertest.HarkExec})
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// A short directory keeps the socket path under 100 bytes.
func newHarness(t *testing.T) *harness {
	t.Helper()
	dir, err := os.MkdirTemp("", "ht")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, sub := range []string{"home", "llm", "config/hark"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "llm", "my-script"), []byte(fakeLLM), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := servertest.Config(dir, harktest.IDs(), harktest.Clock())
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	var serverErr error
	go func() {
		serverErr = server.Run(ctx, cfg)
		close(stopped)
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
		if serverErr != nil {
			t.Errorf("server: %v", serverErr)
		}
	})
	if err := clienttest.WaitReady(cfg.Socket, stopped); err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg.Socket, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, dir: dir, socket: cfg.Socket, c: c}
}

func (h *harness) path(name string) string {
	return filepath.Join(h.dir, name)
}

func (h *harness) getenv(key string) string {
	if value, ok := h.env[key]; ok {
		return value
	}
	return map[string]string{
		"HARK_SERVER":     h.socket,
		"HOME":            h.path("home"),
		"XDG_STATE_HOME":  h.path("state"),
		"XDG_CONFIG_HOME": h.path("config"),
	}[key]
}

func (h *harness) start(args ...string) {
	h.t.Helper()
	h.startFromFile(append([]string{"--llm", h.path("llm/my-script")}, args...)...)
}

func (h *harness) startFromFile(args ...string) {
	h.t.Helper()
	if h.titler != nil {
		h.t.Fatal("the titler is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{cancel: cancel, code: make(chan int, 1), stdout: &buffer{}, stderr: &buffer{}}
	h.titler = r
	go func() { r.code <- run(ctx, args, h.getenv, r.stdout, r.stderr) }()
	h.t.Cleanup(func() { h.stop() })
	h.waitFor("the state file", func() bool {
		_, err := os.Stat(h.path("state/hark/titler.pos"))
		return err == nil
	})
}

func (h *harness) stop() {
	h.t.Helper()
	r := h.titler
	if r == nil {
		return
	}
	h.titler = nil
	r.cancel()
	if code := <-r.code; code != 0 {
		h.t.Errorf("the titler exited with %d; stderr:\n%s", code, r.stderr.String())
	}
}

func (h *harness) waitFor(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !ok() {
		if time.Now().After(deadline) {
			stderr := ""
			if h.titler != nil {
				stderr = h.titler.stderr.String()
			}
			h.t.Fatalf("no %s after %s; titler stderr:\n%s", what, waitTimeout, stderr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *harness) handled(position int64) {
	h.t.Helper()
	h.waitFor("position "+strconv.FormatInt(position, 10)+" handled", func() bool {
		data, _ := os.ReadFile(h.path("state/hark/titler.pos"))
		saved, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		return err == nil && saved >= position
	})
}

func turns(n int) string {
	return strings.Repeat("reply SECRET-REPLY\n---\n", n-1) + "reply SECRET-REPLY\n"
}

func (h *harness) session(title string, n int) string {
	h.t.Helper()
	id, err := h.c.NewSession(h.t.Context(), client.NewSession{Title: title, Runtime: "scripted", Script: turns(n), Cwd: h.dir})
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) events(id, name string) []client.Event {
	h.t.Helper()
	var found []client.Event
	err := h.c.Stream(h.t.Context(), "/sessions/"+id+"/events?type="+name, func(frame client.Frame) error {
		e, err := decode(frame)
		found = append(found, e)
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return found
}

// turn sends text and returns the position of the session's nth turn end.
func (h *harness) turn(id, text string, n int) int64 {
	h.t.Helper()
	if _, err := h.c.Send(h.t.Context(), id, text); err != nil {
		h.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(h.t.Context(), waitTimeout)
	defer cancel()
	var position int64
	count := 0
	done := errors.New("done")
	err := h.c.Follow(ctx, "/sessions/"+id+"/events?type=turn-ended", 0, func(e client.Event) error {
		if count++; count == n {
			position = e.Position
			return done
		}
		return nil
	}, func(client.State, error) {})
	if !errors.Is(err, done) {
		h.t.Fatalf("session %s: no turn end %d: %v", id, n, err)
	}
	return position
}

func (h *harness) title(id string) string {
	h.t.Helper()
	s, err := h.c.Session(h.t.Context(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return s.Title
}

func (h *harness) calls() int {
	data, err := os.ReadFile(h.path("llm/count"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return n
}

func (h *harness) prompt(n int) string {
	h.t.Helper()
	data, err := os.ReadFile(h.path("llm/prompt." + strconv.Itoa(n)))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func (h *harness) write(name, text string) {
	h.t.Helper()
	if err := os.WriteFile(h.path(name), []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) wantCalls(n int) {
	h.t.Helper()
	if got := h.calls(); got != n {
		h.t.Fatalf("the model was called %d times, want %d", got, n)
	}
}

func (h *harness) wantTitle(id, want string) {
	h.t.Helper()
	if got := h.title(id); got != want {
		h.t.Fatalf("title = %q, want %q", got, want)
	}
}

func decode(frame client.Frame) (client.Event, error) {
	var e client.Event
	err := json.Unmarshal([]byte(frame.Data), &e)
	return e, err
}

func TestTitlesWhatTheSessionIsAboutFromItsUserMessages(t *testing.T) {
	h := newHarness(t)
	h.start()
	id := h.session("", 2)
	h.handled(h.turn(id, "Pull up PR 123", 1))
	h.wantTitle(id, "Title 1")
	first := h.prompt(1)
	for _, want := range []string{"The session has no title yet: always write one.", "<message>\nPull up PR 123\n</message>"} {
		if !strings.Contains(first, want) {
			t.Errorf("turn 1's prompt lacks %q:\n%s", want, first)
		}
	}

	h.write("llm/title", "Review PR 123\n")
	h.handled(h.turn(id, "Let's review it", 2))
	h.wantTitle(id, "Review PR 123")
	second := h.prompt(2)
	for _, want := range []string{
		"Current title: Title 1",
		"Keep the current title unless the focus has clearly moved",
		`the title is "Review PR 123", not "Pull up`,
		"Name the change the user wants made",
		"Never start the title with \"Plan\"",
		"PR and issue numbers, a file, a machine",
		`Keep abbreviations as the user wrote them: "PR", not "pull request"`,
		"At most 5 words, always starting with a verb",
		"Sentence case, with no quotes and no trailing period",
		"Output only the title",
		"<message>\nPull up PR 123\n</message>\n\n<message>\nLet's review it\n</message>",
	} {
		if !strings.Contains(second, want) {
			t.Errorf("turn 2's prompt lacks %q:\n%s", want, second)
		}
	}
	if strings.Contains(first+second, "SECRET-REPLY") {
		t.Errorf("a prompt holds the agent's reply")
	}
	titled := h.events(id, "session-titled")
	if len(titled) != 2 || !strings.Contains(string(titled[1].Metadata), `"client":"hark-titler"`) {
		t.Errorf("session-titled events: %v", titled)
	}
	want := `{"sessionId":"` + id + `","turn":1,"title":"Title 1"}` + "\n" + `{"sessionId":"` + id + `","turn":2,"title":"Review PR 123"}` + "\n"
	if got := h.titler.stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestTitlesOnlyOnTheScheduledTurns(t *testing.T) {
	h := newHarness(t)
	h.start()
	id := h.session("", 9)
	want := []int{1, 2, 2, 3, 3, 3, 3, 4, 4}
	for n := 1; n <= 9; n++ {
		h.handled(h.turn(id, "message "+strconv.Itoa(n), n))
		h.wantCalls(want[n-1])
	}
	h.wantTitle(id, "Title 4")
	if !strings.Contains(h.prompt(4), "<message>\nmessage 8\n</message>") {
		t.Errorf("turn 8's prompt:\n%s", h.prompt(4))
	}
	h.stop()

	h.start("--schedule", "3")
	other := h.session("", 3)
	h.handled(h.turn(other, "one", 1))
	h.handled(h.turn(other, "two", 2))
	h.wantCalls(4)
	h.handled(h.turn(other, "three", 3))
	h.wantCalls(5)
}

func TestNeverChangesATitleSomeoneElseSet(t *testing.T) {
	h := newHarness(t)
	h.start()
	chosen := h.session("Fix the login bug", 2)
	h.handled(h.turn(chosen, "go", 1))
	renamed := h.session("", 2)
	other, err := client.New(h.socket, "hark-tui", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Call(t.Context(), http.MethodPost, "/sessions/"+renamed+"/title", map[string]string{"title": "My name"}); err != nil {
		t.Fatal(err)
	}
	h.handled(h.turn(renamed, "go", 1))
	h.wantCalls(0)

	retitled := h.session("", 2)
	h.handled(h.turn(retitled, "go", 1))
	h.wantTitle(retitled, "Title 1")
	if _, err := h.c.Call(t.Context(), http.MethodPost, "/sessions/"+retitled+"/title", map[string]string{"title": "Mine now"}); err != nil {
		t.Fatal(err)
	}
	h.handled(h.turn(retitled, "more", 2))
	h.wantCalls(1)
	h.wantTitle(chosen, "Fix the login bug")
	h.wantTitle(renamed, "My name")
	h.wantTitle(retitled, "Mine now")
}

func TestAnUnchangedTitleRecordsNothing(t *testing.T) {
	h := newHarness(t)
	h.write("llm/title", "Review PR 123\n")
	h.start()
	id := h.session("", 2)
	h.handled(h.turn(id, "Review PR 123", 1))
	h.handled(h.turn(id, "Go on", 2))
	h.wantCalls(2)
	if titled := h.events(id, "session-titled"); len(titled) != 1 {
		t.Errorf("%d session-titled events, want 1", len(titled))
	}
}

func TestResumesAfterTheSavedPosition(t *testing.T) {
	h := newHarness(t)
	h.start()
	id := h.session("", 2)
	h.handled(h.turn(id, "first", 1))
	h.stop()
	second := h.turn(id, "second", 2)
	h.wantCalls(1)
	h.start()
	h.handled(second)
	h.wantCalls(2)
	h.wantTitle(id, "Title 2")
	if !strings.Contains(h.prompt(2), "first") || !strings.Contains(h.prompt(2), "second") {
		t.Errorf("the resumed prompt:\n%s", h.prompt(2))
	}
}

func TestTheFirstRunLeavesPastTurnsAlone(t *testing.T) {
	h := newHarness(t)
	past := h.session("", 2)
	h.turn(past, "before the titler", 1)
	h.start()
	id := h.session("", 1)
	h.handled(h.turn(id, "after", 1))
	h.wantCalls(1)
	h.wantTitle(past, "")
	h.wantTitle(id, "Title 1")
}

func TestSkipsKilledAndArchivedSessions(t *testing.T) {
	h := newHarness(t)
	killed := h.session("", 2)
	h.turn(killed, "go", 1)
	archived := h.session("", 2)
	last := h.turn(archived, "go", 1)
	for _, call := range []string{"/sessions/" + killed + "/kill", "/sessions/" + archived + "/archive"} {
		if _, err := h.c.Call(t.Context(), http.MethodPost, call, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(h.path("state/hark"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.write("state/hark/titler.pos", "0\n")
	h.start()
	h.handled(last)
	h.wantCalls(0)
}

func TestFailedOrEmptyOutputIsSkipped(t *testing.T) {
	h := newHarness(t)
	h.start("--llm", "echo oops >&2; exit 3", "--schedule", "1,2")
	id := h.session("", 1)
	h.handled(h.turn(id, "go", 1))
	h.wantTitle(id, "")
	if got := h.titler.stderr.String(); !strings.Contains(got, "oops") || !strings.Contains(got, "--llm: exit status 3") {
		t.Errorf("stderr = %q", got)
	}
	h.stop()
	h.start("--llm", `printf '\n  ""\n'`)
	other := h.session("", 1)
	h.handled(h.turn(other, "go", 1))
	h.wantTitle(other, "")
	if got := h.titler.stderr.String(); !strings.Contains(got, "printed no title") {
		t.Errorf("stderr = %q", got)
	}
}

func TestUsesTheConfiguredPrompt(t *testing.T) {
	h := newHarness(t)
	h.write("config/hark/titler.md", "config prompt, turn {{.Turn}}: {{.Messages}}")
	h.start()
	id := h.session("", 1)
	h.handled(h.turn(id, "hello", 1))
	if got := h.prompt(1); got != "config prompt, turn 1: <message>\nhello\n</message>" {
		t.Errorf("prompt = %q", got)
	}
	h.stop()

	h.write("mine.md", "my prompt{{if not .Title}}, untitled{{end}}")
	h.start("--prompt", h.path("mine.md"))
	other := h.session("", 1)
	h.handled(h.turn(other, "hello", 1))
	if got := h.prompt(2); got != "my prompt, untitled" {
		t.Errorf("prompt = %q", got)
	}
}

// As the example unit runs it: no flags, the token in a credential, and a server reached over HTTP that wants it.
func TestRunsFromItsFileAndTheCredentialAlone(t *testing.T) {
	h := newHarness(t)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cred-secret" {
			http.Error(w, `{"error":"no token"}`, http.StatusUnauthorized)
			return
		}
		proxy := &httputil.ReverseProxy{Transport: client.HTTP(h.socket).Transport, FlushInterval: -1, Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host = "http", "hark"
			p.Out.Header.Del("Authorization")
		}}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	h.write("hark-server-token", "cred-secret\n")
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("CREDENTIALS_DIRECTORY", h.dir)
	t.Setenv("HARK_SERVER_TOKEN", "env-secret")
	h.env = map[string]string{"HARK_SERVER": "", "CREDENTIALS_DIRECTORY": h.dir}
	h.write("config/hark/hark.toml", "modle = a typo of the server's\n")
	h.write("config/hark/titler.toml", `llm = "my-script; echo \"$PATH ${HARK_SERVER_TOKEN-unset} ${CREDENTIALS_DIRECTORY-unset}\" > `+h.path("llm/env")+`"
schedule = [2]
server = "`+front.URL+`"
extra-path = ["`+h.path("llm")+`"]
`)
	h.startFromFile()
	id := h.session("", 2)
	h.handled(h.turn(id, "Pull up PR 123", 1))
	h.wantCalls(0)
	h.handled(h.turn(id, "Review it", 2))
	h.wantTitle(id, "Title 1")
	env, err := os.ReadFile(h.path("llm/env"))
	if want := "/usr/bin:/bin:" + h.path("llm") + " unset unset\n"; err != nil || string(env) != want {
		t.Errorf("the command's environment is %q, %v; want %q", env, err, want)
	}
}
