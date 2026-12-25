package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/claudecompact"
	"hark/client"
	"hark/config"
	"hark/harktest"
	"hark/harktest/fakeclaude"
	"hark/harktest/servertest"
	"hark/runtimes/claudecode"
	"hark/server"
)

const waitTimeout = 30 * time.Second

func TestMain(m *testing.M) {
	harktest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": servertest.HarkExec, "claude": fakeclaude.Main, "hark-claude-compact": claudecompact.Main})
}

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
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

// clock is shared by the server and the compactor, and only moves when a test says so.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type running struct {
	cancel context.CancelFunc
	done   chan error
	// looks counts the times the compactor has read the log to its end and looked at every session.
	looks          atomic.Int64
	stdout, stderr buffer
}

type harness struct {
	t         *testing.T
	dir       string
	socket    string
	clock     *clock
	c         *client.Client
	compactor *running
}

// A short directory keeps the socket path under 100 bytes.
func newHarness(t *testing.T, claude ...string) *harness {
	t.Helper()
	dir, err := os.MkdirTemp("", "hc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	h := &harness{t: t, dir: dir, clock: &clock{now: harktest.Start}}
	for _, sub := range []string{"home", "fake"} {
		if err := os.Mkdir(h.path(sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	h.write("fake/script.jsonl", strings.Join(claude, ""))
	cfg := servertest.Config(dir, harktest.IDs(), h.clock.Now)
	// What compacts a session takes its settings from the file.
	h.write("hark.toml", fmt.Sprintf("[claude]\npath = %q\nconfig-dir = %q\nenv = { FAKE_CLAUDE_DIR = %q }\n", cfg.Claude.Path, h.path("fake/config"), h.path("fake")))
	settings, err := config.Load(h.path("hark.toml"), true)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Claude, cfg.ConfigFile = claudecode.FromSettings(settings), h.path("hark.toml")
	h.socket = cfg.Socket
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
	if err := servertest.WaitReady(cfg.Socket, stopped); err != nil {
		t.Fatal(err)
	}
	if h.c, err = client.New(cfg.Socket, "test", "", ""); err != nil {
		t.Fatal(err)
	}
	return h
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../hark/testdata/claude/" + name + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// answer is a turn that answers at once with a context of that many tokens, of a window of 1,000,000.
func answer(t *testing.T, tokens int) string {
	t.Helper()
	return strings.ReplaceAll(fixture(t, "reply"), `"cache_read_input_tokens":653`, `"cache_read_input_tokens":`+strconv.Itoa(tokens-492))
}

// answerThenWait goes on after the answer until file exists, as a turn does whose last command takes long.
func answerThenWait(t *testing.T, tokens int, file string) string {
	t.Helper()
	text := strings.TrimSpace(answer(t, tokens))
	last := strings.LastIndex(text, "\n")
	return text[:last] + "\n# wait-for " + file + text[last:] + "\n"
}

func (h *harness) path(name string) string {
	return filepath.Join(h.dir, name)
}

func (h *harness) write(name, text string) {
	h.t.Helper()
	if err := os.WriteFile(h.path(name), []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) start(args ...string) {
	h.t.Helper()
	opts, err := parse(args...)
	if err != nil {
		h.t.Fatal(err)
	}
	r := &running{done: make(chan error, 1)}
	c, err := newCompactor(opts, func(key string) string { return map[string]string{"HARK_SERVER": h.socket}[key] }, &r.stdout, &r.stderr)
	if err != nil {
		h.t.Fatal(err)
	}
	c.tick = 10 * time.Millisecond
	c.now = func() time.Time {
		r.looks.Add(1)
		return h.clock.Now()
	}
	var ctx context.Context
	ctx, r.cancel = context.WithCancel(context.Background())
	go func() { r.done <- c.run(ctx) }()
	h.compactor = r
	h.t.Cleanup(h.stop)
}

func (h *harness) stop() {
	h.t.Helper()
	if h.compactor == nil {
		return
	}
	h.compactor.cancel()
	if err := <-h.compactor.done; !errors.Is(err, context.Canceled) {
		h.t.Errorf("the compactor stopped with %v", err)
	}
	h.compactor = nil
}

func (h *harness) waitFor(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !ok() {
		if time.Now().After(deadline) {
			stderr := ""
			if h.compactor != nil {
				stderr = h.compactor.stderr.String()
			}
			h.t.Fatalf("no %s after %s; compactor stderr:\n%s", what, waitTimeout, stderr)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// looked waits until the compactor has seen everything up to now and decided on it.
func (h *harness) looked() {
	h.t.Helper()
	from := h.compactor.looks.Load()
	h.waitFor("look at the sessions", func() bool { return h.compactor.looks.Load() >= from+3 })
}

func (h *harness) session() string {
	h.t.Helper()
	id, err := h.c.NewSession(h.t.Context(), client.NewSession{Runtime: "claude-code", Cwd: h.dir})
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) send(id, text string) {
	h.t.Helper()
	if _, err := h.c.Send(h.t.Context(), id, text); err != nil {
		h.t.Fatal(err)
	}
}

// turn sends a message and waits for the end of the session's nth turn.
func (h *harness) turn(id string, n int) {
	h.t.Helper()
	h.send(id, "message "+strconv.Itoa(n))
	h.await(id, "turn-ended", n)
}

func (h *harness) events(id, name string) []client.Event {
	h.t.Helper()
	var found []client.Event
	err := h.c.Stream(h.t.Context(), "/sessions/"+id+"/events?type="+name, func(frame client.Frame) error {
		var e client.Event
		err := json.Unmarshal([]byte(frame.Data), &e)
		found = append(found, e)
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return found
}

func (h *harness) await(id, name string, n int) {
	h.t.Helper()
	h.waitFor(fmt.Sprintf("%s %d", name, n), func() bool { return len(h.events(id, name)) >= n })
}

func (h *harness) wantRequests(id string, n int) {
	h.t.Helper()
	h.looked()
	requests := h.events(id, "run-requested")
	if len(requests) != n {
		h.t.Fatalf("%d compactions were requested, want %d; compactor stderr:\n%s", len(requests), n, h.compactor.stderr.String())
	}
	for _, e := range requests {
		if !strings.Contains(string(e.Metadata), `"client":"hark-compactor"`) {
			h.t.Errorf("a request's metadata is %s", e.Metadata)
		}
	}
}

func (h *harness) wantQuiet() {
	h.t.Helper()
	if got := h.compactor.stderr.String(); got != "" {
		h.t.Errorf("the compactor logged:\n%s", got)
	}
}

func TestCompactsAnIdleSessionOnceBeforeItsCacheExpires(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), fixture(t, "compact_manual"), answer(t, 3_000))
	h.write("compact-go", "")
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.wantRequests(id, 0)
	h.clock.advance(55*time.Minute - time.Second)
	h.wantRequests(id, 0)
	h.clock.advance(time.Second)
	h.await(id, "context-replaced", 1)
	h.wantRequests(id, 1)
	request := h.events(id, "run-requested")[0]
	var data struct {
		RunID string `json:"runId"`
	}
	if err := json.Unmarshal(request.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"sessionId":"%s","reason":"idle","contextTokens":100000,"runId":"%s","position":%d}`+"\n", id, data.RunID, request.Position)
	if got := h.compactor.stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}

	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 1)
	h.turn(id, 2)
	bound := h.events(id, "runtime-session-bound")
	if len(bound) != 2 || !strings.Contains(string(bound[1].Data), `"start":"replacement"`) {
		t.Errorf("the next message didn't run on the compacted version: %v", bound)
	}
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 1)
	h.wantQuiet()
}

func TestLeavesASmallSessionAlone(t *testing.T) {
	h := newHarness(t, answer(t, 99_999), answer(t, 100_000), fixture(t, "compact_manual"))
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 0)
	h.turn(id, 2)
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 1)
}

// The clock jumps as it does when the machine wakes up.
func TestLeavesASessionWhoseCacheHasExpiredAlone(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), answer(t, 700_000))
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.wantRequests(id, 0)
	h.clock.advance(57 * time.Minute)
	h.wantRequests(id, 0)
	h.stop()

	h.turn(id, 2)
	h.clock.advance(57 * time.Minute)
	h.start()
	h.wantRequests(id, 0)
	h.wantQuiet()
}

func TestCompactsALargeSessionWhileTheUserKeepsChatting(t *testing.T) {
	h := newHarness(t, answer(t, 349_999), answer(t, 350_000), fixture(t, "compact_manual"),
		answer(t, 360_000), answerThenWait(t, 370_000, "go"), answer(t, 3_000))
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.wantRequests(id, 0)
	h.turn(id, 2)
	// The copy has taken its part of the script, so the next turn gets the one after it.
	h.waitFor("running compaction", func() bool {
		cursor, _ := os.ReadFile(h.path("fake/cursor"))
		return string(cursor) == "3"
	})

	h.turn(id, 3)
	h.wantRequests(id, 1)
	h.send(id, "message 4")
	h.await(id, "assistant-message-completed", 4)
	h.write("compact-go", "")
	h.await(id, "context-replaced", 1)
	h.write("go", "")
	h.await(id, "turn-ended", 4)
	h.wantRequests(id, 1)

	h.turn(id, 5)
	h.wantRequests(id, 1)
	if bound := h.events(id, "runtime-session-bound"); len(bound) != 2 {
		t.Errorf("%d runtime sessions were bound, want 2", len(bound))
	}
	if got := h.compactor.stdout.String(); !strings.Contains(got, `"reason":"size","contextTokens":350000`) {
		t.Errorf("stdout = %q", got)
	}
	h.wantQuiet()
}

// With messages waiting, the next turn has started before the compactor sees the last one's end.
func TestCompactsALargeSessionWhoseNextTurnHasStarted(t *testing.T) {
	h := newHarness(t, answer(t, 700_000), answerThenWait(t, 710_000, "go"), fixture(t, "compact_manual"))
	h.write("compact-go", "")
	id := h.session()
	h.turn(id, 1)
	h.send(id, "message 2")
	h.await(id, "assistant-message-completed", 2)
	h.start()
	h.wantRequests(id, 1)
	h.write("go", "")
	h.await(id, "context-replaced", 1)
	h.wantRequests(id, 1)
}

func TestARestartCompactsOnTimeAndNeverTwice(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), fixture(t, "compact_manual"))
	h.write("compact-go", "")
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.clock.advance(10 * time.Minute)
	h.wantRequests(id, 0)
	h.stop()
	h.clock.advance(44 * time.Minute)
	h.start()
	h.wantRequests(id, 0)
	h.clock.advance(time.Minute)
	h.await(id, "context-replaced", 1)
	h.stop()
	h.start()
	h.wantRequests(id, 1)
	h.wantQuiet()
}

func TestAReplacedContextIsNotCompactedForItsOldSize(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), answerThenWait(t, 700_000, "go"), answer(t, 3_000), answer(t, 700_000), fixture(t, "compact_manual"))
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.wantRequests(id, 0)
	h.replaceContext(id)
	h.looked()
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 0)

	h.send(id, "message 2")
	h.await(id, "assistant-message-completed", 2)
	h.replaceContext(id)
	h.write("go", "")
	h.await(id, "turn-ended", 2)
	h.wantRequests(id, 0)
	h.turn(id, 3)
	h.wantRequests(id, 0)
	h.turn(id, 4)
	h.wantRequests(id, 1)
	h.wantQuiet()
}

// replaceContext replaces the session's context up to its last finished turn.
func (h *harness) replaceContext(id string) {
	h.t.Helper()
	ended := h.events(id, "turn-ended")
	body := map[string]any{"upTo": ended[len(ended)-1].Position, "text": "SUMMARY"}
	if _, err := h.c.Call(h.t.Context(), http.MethodPost, "/sessions/"+id+"/context", body); err != nil {
		h.t.Fatal(err)
	}
}

func TestAFailedCompactionWaitsForAnotherTurn(t *testing.T) {
	h := newHarness(t, answer(t, 700_000), fixture(t, "compact_nothing"), answer(t, 700_000), fixture(t, "compact_manual"))
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.await(id, "run-ended", 1)
	h.wantRequests(id, 1)
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 1)
	h.stop()
	h.start()
	h.wantRequests(id, 1)
	h.turn(id, 2)
	h.wantRequests(id, 2)
}

func TestACompactionAnyoneAsksForCountsAndNoOtherCommandDoes(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), fixture(t, "compact_manual"))
	h.start()
	id := h.session()
	h.turn(id, 1)
	run := map[string]any{"after": "turn-ended", "command": []string{"true"}, "cwd": h.dir}
	if _, err := h.c.Call(t.Context(), http.MethodPost, "/sessions/"+id+"/runs", run); err != nil {
		t.Fatal(err)
	}
	h.await(id, "run-ended", 1)
	h.looked()
	if _, err := h.c.Compact(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	h.await(id, "run-started", 2)
	h.looked()
	h.clock.advance(55 * time.Minute)
	h.looked()
	h.write("compact-go", "")
	h.await(id, "context-replaced", 1)
	h.looked()
	if got := h.compactor.stdout.String(); got != "" {
		t.Errorf("it asked too: %s", got)
	}
	h.wantQuiet()
}

func TestARunningTurnIsNotIdleAndItsEndIsNoUseOfTheCache(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), answerThenWait(t, 100_000, "go"))
	h.start()
	id := h.session()
	h.turn(id, 1)
	h.send(id, "message 2")
	h.await(id, "assistant-message-completed", 2)
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 0)
	h.clock.advance(5 * time.Minute)
	h.write("go", "")
	h.await(id, "turn-ended", 2)
	h.wantRequests(id, 0)
	h.clock.advance(55 * time.Minute)
	h.wantRequests(id, 0)
}

func TestSkipsKilledAndArchivedSessionsAndOtherRuntimes(t *testing.T) {
	h := newHarness(t, answer(t, 100_000), answer(t, 100_000))
	h.start("--min-tokens", "0")
	killed, archived := h.session(), h.session()
	h.turn(killed, 1)
	h.turn(archived, 1)
	for _, call := range []string{"/sessions/" + killed + "/kill", "/sessions/" + archived + "/archive"} {
		if _, err := h.c.Call(t.Context(), http.MethodPost, call, nil); err != nil {
			t.Fatal(err)
		}
	}
	scripted, err := h.c.NewSession(t.Context(), client.NewSession{Runtime: "scripted", Script: "reply hi\n", Cwd: h.dir})
	if err != nil {
		t.Fatal(err)
	}
	h.turn(scripted, 1)
	h.clock.advance(55 * time.Minute)
	for _, id := range []string{killed, archived, scripted} {
		h.wantRequests(id, 0)
	}
	h.wantQuiet()
}

// fakeServer has one session, whose last turn ended at harktest.Start, and answers every request to compact it alike.
type fakeServer struct {
	spawnedBy string
	context   int
	window    int
	status    int
	requests  atomic.Int64
}

func (f *fakeServer) harness(t *testing.T) *harness {
	t.Helper()
	dir, err := os.MkdirTemp("", "hc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	h := &harness{t: t, dir: dir, socket: filepath.Join(dir, "s.sock"), clock: &clock{now: harktest.Start}}
	at := harktest.Start.Format(time.RFC3339)
	event := func(w http.ResponseWriter, position int, name, data string) {
		fmt.Fprintf(w, "id: %d\ndata: {\"position\":%d,\"type\":\"%s.v1\",\"data\":%s,\"recordedAt\":\"%s\"}\n\n", position, position, name, data, at)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("follow") != "" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.URL.Query().Get("since") == "0" {
			event(w, 1, "turn-started", `{"sessionId":"a"}`)
			event(w, 3, "context-window-reported", fmt.Sprintf(`{"sessionId":"a","contextWindow":%d}`, cmp.Or(f.window, 1_000_000)))
			event(w, 4, "turn-ended", fmt.Sprintf(`{"sessionId":"a","contextTokens":%d}`, f.context))
		}
	})
	mux.HandleFunc("GET /sessions/a/events", func(w http.ResponseWriter, r *http.Request) {
		event(w, 2, "assistant-message-completed", `{"sessionId":"a"}`)
	})
	mux.HandleFunc("GET /sessions/a", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"sessionId":"a","runtime":"claude-code","status":"idle","spawnedBy":%q}`, f.spawnedBy)
	})
	mux.HandleFunc("POST /sessions/a/runs", func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		w.WriteHeader(f.status)
		fmt.Fprint(w, `{"position":5,"error":"not now"}`)
	})
	listener, err := net.Listen("unix", h.socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(listener)
	t.Cleanup(func() { srv.Close() })
	return h
}

func TestSubagentsAreCompactedForTheirSizeOnlyUnlessAskedFor(t *testing.T) {
	for _, tc := range []struct {
		context int
		args    []string
		want    int64
	}{
		{100_000, nil, 0},
		{100_000, []string{"--children"}, 1},
		{350_000, nil, 1},
		{350_000, []string{"--max-tokens", "0"}, 0},
		{500_000, []string{"--max-tokens", "0"}, 1},
	} {
		f := &fakeServer{spawnedBy: "b", context: tc.context, status: http.StatusOK}
		h := f.harness(t)
		h.clock.advance(55 * time.Minute)
		h.start(tc.args...)
		h.looked()
		if got := f.requests.Load(); got != tc.want {
			t.Errorf("%d tokens, %q: %d requests, want %d", tc.context, tc.args, got, tc.want)
		}
	}
}

func TestTheSizeLimitsOnEachWindow(t *testing.T) {
	for _, tc := range []struct {
		context, window int
		want            int64
	}{
		{349_999, 1_000_000, 0},
		{350_000, 1_000_000, 1},
		{99_999, 200_000, 0},
		{100_000, 200_000, 1},
		{49_999, 100_000, 0},
		{50_000, 100_000, 1},
	} {
		f := &fakeServer{spawnedBy: "none", context: tc.context, window: tc.window, status: http.StatusOK}
		h := f.harness(t)
		h.start()
		h.looked()
		if got := f.requests.Load(); got != tc.want {
			t.Errorf("%d of %d tokens: %d requests, want %d", tc.context, tc.window, got, tc.want)
		}
	}
}

// Its context is under the size limit of its window, so only the minimum decides.
func TestAnIdleSessionBelowTheMinimumIsLeftAloneOnASmallWindow(t *testing.T) {
	f := &fakeServer{spawnedBy: "none", context: 49_999, window: 100_000, status: http.StatusOK}
	h := f.harness(t)
	h.clock.advance(55 * time.Minute)
	h.start()
	h.looked()
	if got := f.requests.Load(); got != 0 {
		t.Errorf("%d requests, want 0", got)
	}
}

func TestARefusalIsLoggedAndNotRepeated(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusInternalServerError} {
		f := &fakeServer{spawnedBy: "none", context: 600_000, status: status}
		h := f.harness(t)
		h.start()
		h.looked()
		h.looked()
		if got := f.requests.Load(); got != 1 {
			t.Errorf("status %d: %d requests, want 1", status, got)
		}
		if got := h.compactor.stderr.String(); got != "hark-compactor: session a: not now\n" {
			t.Errorf("status %d: stderr = %q", status, got)
		}
	}
}
