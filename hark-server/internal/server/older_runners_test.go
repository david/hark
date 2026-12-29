package server_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/david/hark/hark-runner/protocol/conversations"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/migrations"
	"github.com/david/hark/hark-server/internal/processes"
	"github.com/david/hark/hark-server/internal/server"
)

// A runner that an update leaves running goes on as its version did, so this server must still answer it as then.
func TestARunnerOfAnotherVersionFinishesItsTurn(t *testing.T) {
	all, err := conversations.All()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[string][]string{
		"2026-12-claude.jsonl": {
			"runtime-session-bound.v1", "assistant-thinking-appended.v1", "tool-call-requested.v1", "tool-call-completed.v1", "assistant-message-completed.v1",
			"assistant-thinking-appended.v1", "assistant-text-appended.v1", "assistant-message-completed.v1", "context-window-reported.v1", "turn-ended.v1",
		},
		"2026-12-config-dir.jsonl": {
			"runtime-session-bound.v1", "assistant-thinking-appended.v1", "tool-call-requested.v1", "tool-call-completed.v1", "assistant-message-completed.v1",
			"assistant-thinking-appended.v1", "assistant-text-appended.v1", "assistant-message-completed.v1", "context-window-reported.v1", "turn-ended.v1",
		},
		"2026-12-interrupted.jsonl": {
			"assistant-text-appended.v1", "assistant-message-completed.v1", "tool-call-requested.v1", "tool-call-completed.v1", "tool-call-requested.v1", "tool-call-completed.v1", "turn-ended.v1",
		},
		// Another runner ends the turn that the first one doesn't take.
		"2026-12-start-closed.jsonl": {"turn-ended.v1"},
		"2026-12-start-failed.jsonl": {"turn-ended.v1"},
		"2026-12-start-fork.jsonl": {
			"runtime-session-bound.v1", "assistant-thinking-appended.v1", "tool-call-requested.v1", "tool-call-completed.v1", "assistant-message-completed.v1",
			"assistant-thinking-appended.v1", "assistant-text-appended.v1", "assistant-message-completed.v1", "context-window-reported.v1", "turn-ended.v1",
		},
		"2026-12-start-interrupted.jsonl": {
			"tool-call-requested.v1", "tool-call-completed.v1", "assistant-text-appended.v1", "assistant-message-completed.v1", "tool-call-requested.v1", "tool-call-completed.v1", "turn-ended.v1",
		},
		"2026-12-start-refused.jsonl": {"assistant-text-appended.v1", "session-killed.v1", "turn-ended.v1"},
		"2026-12-timeout.jsonl":       {"tool-call-requested.v1", "tool-call-completed.v1", "assistant-text-appended.v1", "assistant-message-completed.v1", "turn-ended.v1"},
		"newer-than-this.jsonl":       {"assistant-text-appended.v1", "turn-ended.v1"},
	}
	if len(all) != len(wants) {
		t.Errorf("there are %d conversations, want %d", len(all), len(wants))
	}
	for _, c := range all {
		t.Run(c.Name, func(t *testing.T) { replay(t, c.Lines, wants[c.Name]) })
	}
}

const recordedSession, runnerID, runnerSecret = "00000000-0000-7000-8000-000000000001", "the-runner", "its-secret"

// replay is of the last turn, as this server finds the runner in it.
func replay(t *testing.T, lines []conversations.Line, want []string) {
	turn, session := "", ""
	turnOf := func(l conversations.Line) string {
		var record struct {
			TurnID string `json:"turnId"`
		}
		json.Unmarshal(l.Record, &record)
		return record.TurnID
	}
	for _, l := range lines {
		turn = cmp.Or(turnOf(l), turn)
		var start struct {
			Session struct {
				SessionID string `json:"sessionId"`
			} `json:"session"`
		}
		if json.Unmarshal(l.Start, &start) == nil {
			session = start.Session.SessionID
		}
	}

	process := asleep(t)
	dir := t.TempDir()
	srv := startServer(t, func(cfg *server.Config) {
		cfg.Socket, cfg.DB = filepath.Join(dir, "s.sock"), filepath.Join(dir, "hark.db")
		leaveTurn(t, cfg.DB, turn, process)
	})
	runner := func(method, path string, body []byte) *http.Response {
		req, err := http.NewRequestWithContext(t.Context(), method, "http://hark/runners/"+runnerID+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+runnerSecret)
		resp, err := srv.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: got %s", path, resp.Status)
		}
		return resp
	}
	stream := runner(http.MethodGet, "/orders?turn="+turn, nil)
	defer stream.Body.Close()
	orders := make(chan string, 10)
	go func() {
		defer close(orders)
		decoder := jsontext.NewDecoder(stream.Body)
		for {
			order, err := decoder.ReadValue()
			if err != nil {
				return
			}
			orders <- string(order)
		}
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-orders:
			if got != want {
				t.Fatalf("got the order %s, want %s", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no order %s", want)
		}
	}

	stopped, closed := false, false
	for _, l := range lines {
		switch other := turnOf(l); {
		case other != "" && other != turn:
			// The server before this one has it.
		case l.Start != nil:
			// It has started already.
		case strings.HasPrefix(string(l.Order), `{"type":"turn"`):
			// It has the turn already.
		case l.Order != nil:
			if strings.Contains(string(l.Order), "interrupt") {
				srv.post(t, "/sessions/"+recordedSession+"/interrupt", "")
			}
			if stopped = string(l.Order) == `{"type":"stop"}`; stopped {
				srv.post(t, "/sessions/"+recordedSession+"/kill", "")
			}
			expect(string(l.Order))
		default:
			closed = strings.Contains(string(l.Record), `"type":"closed"`)
			want := string(l.Answer)
			if session != "" {
				want = strings.ReplaceAll(want, session, recordedSession)
			}
			// A record comes again whenever its answer was lost.
			for range 2 {
				resp := runner(http.MethodPost, "/records", ownGroup(t, l.Record))
				answer, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || strings.TrimSpace(string(answer)) != want {
					t.Errorf("%s\ngot the answer %s, %v, want %s", l.Record, answer, err, want)
				}
			}
		}
	}
	if !stopped && !closed {
		expect(`{"type":"stop"}`)
	}
	process.Kill()

	_, body := srv.request(t, http.MethodGet, "/sessions/"+recordedSession+"/events", "")
	for deadline := time.Now().Add(20 * time.Second); closed && !strings.Contains(body, "event: turn-ended.v1") && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		_, body = srv.request(t, http.MethodGet, "/sessions/"+recordedSession+"/events", "")
	}
	var got []string
	for line := range strings.Lines(body) {
		if name, ok := strings.CutPrefix(line, "event: "); ok {
			got = append(got, strings.TrimSpace(name))
		}
	}
	if want := slices.Concat([]string{"session-created.v1", "message-received.v1", "turn-started.v1"}, want); !slices.Equal(got, want) {
		t.Errorf("the log has %q, want %q", got, want)
	}
}

// ownGroup puts a process group of this test in the place of the recorded one, whose ID may be anybody's here.
func ownGroup(t *testing.T, record jsontext.Value) []byte {
	var fields map[string]any
	if err := json.Unmarshal(record, &fields); err != nil {
		t.Fatal(err)
	}
	if group, _ := fields["group"].(float64); group == 0 {
		return record
	}
	fields["group"] = asleep(t).PID
	changed, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func asleep(t *testing.T) processes.ProcessID {
	t.Helper()
	cmd := exec.Command("sleep", "600")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	id, err := processes.Identify(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// leaveTurn makes a database as a server leaves it whose runner has the turn.
func leaveTurn(t *testing.T, path, turn string, process processes.ProcessID) {
	t.Helper()
	db, err := migrations.Open(t.Context(), slog.New(slog.DiscardHandler), path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	store := core.NewEventStore(db, harktest.Clock())
	session := storetest.Must(events.ParseSessionID(recordedSession))
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
	storetest.Given(t, store,
		storetest.SessionCreated(recordedSession),
		storetest.MessageReceived(session, message, "hello"),
		events.TurnStarted{SessionID: session, TurnID: storetest.Must(events.ParseTurnID(turn)), MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))},
	)
	secret := sha256.Sum256([]byte(runnerSecret))
	err = store.Do(t.Context(), func(ctx context.Context, q *core.Queries) error {
		if err := q.InsertRunner(ctx, core.InsertRunnerParams{ID: runnerID, SessionID: recordedSession, SecretSum: secret[:], Boot: process.Boot, Pid: int64(process.PID), Started: process.Started, Leader: int64(process.Session)}); err != nil {
			return err
		}
		if err := q.InsertOpenTurn(ctx, turn); err != nil {
			return err
		}
		return q.SetOpenTurnRunner(ctx, core.SetOpenTurnRunnerParams{TurnID: turn, RunnerID: runnerID})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}
