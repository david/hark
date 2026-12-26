package process

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hark/client"
	"hark/runner"
	"hark/runner/protocol"
	"hark/runner/protocol/conversations"
	"hark/runtimes"
)

// A server that starts this runner may be of another version, so the runner must do its turns, and tell of them, as
// the runner of that version did.
func TestTheServerOfAnotherVersionGetsWhatItsRunnerSaid(t *testing.T) {
	all, err := conversations.All()
	if err != nil {
		t.Fatal(err)
	}
	played := 0
	for _, c := range all {
		// What a runner newer than this one says is only for the server.
		if c.Name == "newer-than-this.jsonl" {
			continue
		}
		played++
		t.Run(c.Name, func(t *testing.T) { play(t, c.Lines) })
	}
	if played < 7 {
		t.Errorf("only %d conversations", played)
	}
}

func play(t *testing.T, lines []conversations.Line) {
	// Not t.TempDir, whose path may be too long for a socket.
	dir, err := os.MkdirTemp("", "hark-play-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	// The first conversations are without a start, as each server then started only runners of its own version.
	fields := map[string]any{"protocol": 1, "id": "i", "secret": "s", "runtime": "scripted", "settings": map[string]any{}, "session": map[string]any{"sessionId": "unknown", "options": map[string]any{}}, "token": "t", "maxOutput": 4096, "patienceMs": 60000}
	if lines[0].Start != nil {
		fields = map[string]any{}
		if err := json.Unmarshal(lines[0].Start, &fields); err != nil {
			t.Fatal(err)
		}
		lines = lines[1:]
	}
	fields["socket"], fields["harkPath"], fields["session"].(map[string]any)["cwd"] = filepath.Join(dir, "s.sock"), filepath.Join(dir, "hark"), dir
	fields["mood"] = "only a newer server knows this"
	given, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	start, _, err := read(given, slog.New(slog.NewTextHandler(&logged, nil)))
	if err != nil || logged.Len() > 0 {
		t.Fatalf("the start is no use: %v, %s", err, logged.String())
	}

	r := &recordedRuntime{t: t, dir: dir, inputs: map[string][]byte{}, calls: map[string]string{}}
	s := &recordedServer{t: t, start: start, lines: lines, changed: make(chan struct{})}
	for _, l := range lines {
		switch {
		case l.Record != nil:
			record := decoded[protocol.Record](t, l.Record)
			r.records = append(r.records, record)
			if record.Type == protocol.RecordMessageCompleted {
				r.calls[record.MessageID] = record.Event.CallID
			}
		case l.Order != nil:
			var order struct {
				Turn struct {
					Input  jsontext.Value `json:"input"`
					Window string         `json:"window"`
				} `json:"turn"`
			}
			if err := json.Unmarshal(l.Order, &order); err != nil {
				t.Fatal(err)
			}
			if input := order.Turn.Input; input != nil {
				r.inputs[decoded[protocol.TurnInput](t, input).TurnID], s.window = input, order.Turn.Window
			}
		}
	}
	r.session, _ = json.Marshal(fields["session"])
	r.writeHark()

	listener, err := net.Listen("unix", start.Socket)
	if err != nil {
		t.Fatal(err)
	}
	served := &http.Server{Handler: s.handler()}
	go served.Serve(listener)
	defer served.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := runner.Run(ctx, start, r, []string{"PATH=" + os.Getenv("PATH")}, slog.New(slog.DiscardHandler), server{start: start, http: client.HTTP(start.Socket)}); err != nil {
		t.Error(err)
	}
	if ctx.Err() != nil {
		t.Error("it didn't leave")
	}
	s.check(r)
}

// The status may never change either: a runner that nobody knows any more has to end, whatever it does then.
func TestARunnerThatIsAnswered401Leaves(t *testing.T) {
	dir, err := os.MkdirTemp("", "hark-401-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	start := protocol.Start{Contact: protocol.Contact{ID: "i", Secret: "s", Socket: filepath.Join(dir, "s.sock")}, PatienceMs: 60000}
	listener, err := net.Listen("unix", start.Socket)
	if err != nil {
		t.Fatal(err)
	}
	var knows atomic.Bool
	served := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !knows.Load() || !strings.HasSuffix(r.URL.Path, "/orders") {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"type":"welcome"}{"type":"turn","turn":{"input":{"turnId":"t","turnNumber":1,"messages":[]}}}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})}
	go served.Serve(listener)
	defer served.Close()
	for _, known := range []bool{false, true} {
		knows.Store(known)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		err := runner.Run(ctx, start, runner.Refusing(errors.New("no")), nil, slog.New(slog.DiscardHandler), server{start: start, http: client.HTTP(start.Socket)})
		cancel()
		if !errors.Is(err, runner.ErrDismissed) {
			t.Errorf("orders are answered: %v; it left with %v", known, err)
		}
	}
}

func decoded[T any](t *testing.T, data []byte) T {
	t.Helper()
	var v T
	if err := protocol.Decode(data, &v); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	return v
}

// recordedServer says what the server of a conversation said, each order once it has every record before it.
type recordedServer struct {
	t      *testing.T
	start  protocol.Start
	window string
	lines  []conversations.Line

	mu      sync.Mutex
	got     [][]byte
	limits  [][]byte
	changed chan struct{}
}

// The paths and the header are written out: they may never change.
func (s *recordedServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /runners/"+s.start.ID+"/orders", func(w http.ResponseWriter, r *http.Request) {
		if turn, ok := r.URL.Query()["turn"]; !s.known(w, r) || !ok || turn[0] != "" {
			s.t.Errorf("it asked for orders with %s", r.URL)
			return
		}
		say := func(order []byte) {
			w.Write(append(order, '\n'))
			w.(http.Flusher).Flush()
		}
		before, closed := 0, false
		for _, l := range s.lines {
			if l.Order == nil {
				record := decoded[protocol.Record](s.t, l.Record)
				if closed = record.Type == "closed"; record.Seq > 0 {
					before++
				}
				continue
			}
			if !s.await(r.Context(), before) {
				return
			}
			say(l.Order)
			say([]byte(`{"type":"hum","turnId":"unknown","about":{"unknown":true}}`))
		}
		// After closed, the runner leaves by itself.
		if s.await(r.Context(), before) && !closed {
			say([]byte(`{"type":"stop"}`))
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /runners/"+s.start.ID+"/records", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if !s.known(w, r) || err != nil {
			s.t.Error("a record can't be read", err)
			return
		}
		w.Write(s.answer(data))
	})
	return mux
}

func (s *recordedServer) known(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer "+s.start.Secret {
		http.Error(w, "unknown runner", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *recordedServer) await(ctx context.Context, records int) bool {
	for {
		s.mu.Lock()
		enough, changed := len(s.got) >= records, s.changed
		s.mu.Unlock()
		if enough {
			return true
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return false
		}
	}
}

func (s *recordedServer) answer(record []byte) []byte {
	seq := decoded[protocol.Record](s.t, record).Seq
	s.mu.Lock()
	defer s.mu.Unlock()
	if seq == 0 {
		s.limits = append(s.limits, record)
	} else {
		s.got = append(s.got, record)
	}
	close(s.changed)
	s.changed = make(chan struct{})
	for _, l := range s.lines {
		if l.Record != nil && seq > 0 && decoded[protocol.Record](s.t, l.Record).Seq == seq {
			return l.Answer
		}
	}
	return []byte("{}")
}

func (s *recordedServer) check(r *recordedRuntime) {
	t := s.t
	var want, limits [][]byte
	for _, l := range s.lines {
		switch {
		case l.Record == nil:
		case decoded[protocol.Record](t, l.Record).Seq == 0:
			limits = append(limits, l.Record)
		default:
			want = append(want, l.Record)
		}
	}
	same := func(want, got [][]byte) {
		for i := range max(len(want), len(got)) {
			if i >= len(want) || i >= len(got) {
				t.Errorf("it sent %d records, want %d:\n%s", len(got), len(want), got)
				return
			}
			if missing, err := conversations.Missing(noGroup(t, want[i]), noGroup(t, got[i])); err != nil || missing != "" {
				t.Errorf("%s %v, in\n%s\nwant\n%s", missing, err, got[i], want[i])
			}
		}
	}
	same(want, s.got)
	same(limits, s.limits)

	for _, record := range r.records {
		if record.Type != protocol.RecordToolRequested || !r.exists(record.ToolCallID+".result") {
			continue
		}
		asked, _ := protocol.Encode(record.Call)
		if missing, err := conversations.Missing(asked, []byte(r.read(record.ToolCallID+".request"))); err != nil || missing != "" {
			t.Errorf("hark mw exec got a request where %s %v", missing, err)
		}
		args := fmt.Sprintf("mw exec --max-output %d", s.start.MaxOutput)
		if s.start.SpillDir != "" {
			args += " --spill-dir " + s.start.SpillDir
		}
		ran := strings.Join([]string{args, s.start.Session.SessionID, s.start.Token, s.start.Parent, s.window, s.start.Socket, ""}, "\n")
		if got := r.read(record.ToolCallID + ".ran"); got != ran {
			t.Errorf("the command ran with\n%s\nwant\n%s", got, ran)
		}
	}
}

// noGroup drops the process group, which is another one each time.
func noGroup(t *testing.T, record []byte) []byte {
	fields := map[string]any{}
	if err := json.Unmarshal(record, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["group"] != 0.0 {
		delete(fields, "group")
	}
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// recordedRuntime does what the runtime of a conversation did for its records to be those. inputs has each turn's, and
// calls the runtime's own key for each message.
type recordedRuntime struct {
	t       *testing.T
	dir     string
	host    runtimes.Host
	session []byte
	inputs  map[string][]byte
	records []protocol.Record
	calls   map[string]string
}

func (r *recordedRuntime) read(name string) string {
	data, err := os.ReadFile(filepath.Join(r.dir, name))
	if err != nil {
		r.t.Error(err)
	}
	return string(data)
}

func (r *recordedRuntime) exists(name string) bool {
	_, err := os.Stat(filepath.Join(r.dir, name))
	return err == nil
}

// writeHark writes a hark whose mw exec has each command's recorded result, or none if the command was interrupted.
func (r *recordedRuntime) writeHark() {
	for _, record := range r.records {
		if record.Type != protocol.RecordToolCompleted || record.Result.ExitCode == 130 {
			continue
		}
		data, err := protocol.Encode(record.Result)
		if err == nil {
			err = os.WriteFile(filepath.Join(r.dir, record.ToolCallID+".result"), data, 0o600)
		}
		if err != nil {
			r.t.Fatal(err)
		}
	}
	script := `#!/bin/sh
call=$(dirname "$0")/$HARK_TOOL_CALL_ID
cat > "$call.request"
printf '%s\n' "$*" "$HARK_SESSION_ID" "$HARK_SESSION_TOKEN" "$HARK_PARENT_ID" "$HARK_WINDOW_ID" "$HARK_SERVER" > "$call.ran"
test -e "$call.result" && exec cat "$call.result"
exec sleep 600
`
	if err := os.WriteFile(filepath.Join(r.dir, "hark"), []byte(script), 0o700); err != nil {
		r.t.Fatal(err)
	}
}

func (r *recordedRuntime) got(what string, want []byte, v any) {
	data, err := protocol.Encode(v)
	if err != nil {
		r.t.Error(err)
		return
	}
	if missing, err := conversations.Missing(want, data); err != nil || missing != "" {
		r.t.Errorf("the runtime got %s where %s %v", what, missing, err)
	}
}

func (r *recordedRuntime) Open(_ context.Context, session protocol.Session, host runtimes.Host) (runtimes.Session, error) {
	r.got("a session", r.session, session)
	r.host = host
	for _, record := range r.records {
		if record.Type == protocol.RecordProcessStarted && record.ToolCallID == "" {
			host.Started(1)
		}
	}
	return r, nil
}

func (r *recordedRuntime) Turn(ctx context.Context, in protocol.TurnInput) (<-chan runtimes.Event, error) {
	r.got("a turn", r.inputs[in.TurnID], in)
	var records []protocol.Record
	for _, record := range r.records {
		if record.TurnID != in.TurnID {
			continue
		}
		if record.Type == protocol.RecordClosed {
			return nil, runtimes.ErrClosed
		}
		records = append(records, record)
	}
	events := make(chan runtimes.Event)
	go func() {
		defer close(events)
		for _, record := range records {
			event := runtimes.Event{}
			if e := record.Event; e != nil {
				event = runtimes.Event{CallID: e.CallID, RuntimeMessageID: e.RuntimeMessageID, Model: e.Model, StopReason: e.StopReason, RuntimeSessionID: e.RuntimeSessionID, Start: e.Start, CopyOf: e.CopyOf, RateLimits: e.RateLimits, ContextWindow: e.ContextWindow, Usage: e.Usage}
			}
			switch record.Type {
			case protocol.RecordText:
				kind := runtimes.KindText
				if record.Thinking {
					kind = runtimes.KindThinking
				}
				events <- runtimes.Event{Type: runtimes.TextDelta, CallID: r.calls[record.MessageID], Kind: kind, Text: record.Text}
				event = runtimes.Event{Type: runtimes.BlockEnded, CallID: r.calls[record.MessageID]}
			case protocol.RecordToolRequested:
				if _, err := r.host.Bash(ctx, *record.Call); err != nil {
					r.t.Error(err)
				}
				continue
			case protocol.RecordMessageCompleted:
				event.Type = runtimes.MessageCompleted
			case protocol.RecordBound:
				event.Type = runtimes.SessionBound
			case protocol.RecordContextWindow:
				event.Type = runtimes.ContextWindow
			case protocol.RecordRateLimits:
				event.Type = runtimes.RateLimit
			case protocol.RecordTurnEnded:
				o := record.Outcome
				event = runtimes.Event{Type: runtimes.TurnResult, StopReason: o.StopReason, Errors: o.Errors, RuntimeCostUSD: o.RuntimeCostUSD, TurnCostUSD: o.TurnCostUSD, RuntimeAPIDurationMs: o.RuntimeAPIDurationMs, Received: o.Received}
			default:
				continue
			}
			events <- event
		}
	}()
	return events, nil
}

func (r *recordedRuntime) Interrupt(context.Context) error { return nil }

func (r *recordedRuntime) Close() error { return nil }
