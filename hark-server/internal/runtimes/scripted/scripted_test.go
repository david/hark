package scripted

import (
	"context"
	"encoding/json/v2"
	"reflect"
	"slices"
	"sync"
	"testing"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
)

func TestAScriptIsTurnsSeparatedByDashLinesWithOneStepPerLine(t *testing.T) {
	turns, err := parse("reply one\n\nreply two\n---\nfail boom\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []turn{{{kind: "reply", text: "one"}, {kind: "reply", text: "two"}}, {{kind: "fail", text: "boom"}}}
	if !reflect.DeepEqual(turns, want) {
		t.Errorf("got %+v, want %+v", turns, want)
	}
}

func TestMalformedScriptsAreRefusedWithTheirLine(t *testing.T) {
	for script, want := range map[string]string{
		"":                                      "script line 1: turn 1 has no steps",
		"reply a\n---\n":                        "script line 2: turn 2 has no steps",
		"reply\n":                               "script line 1: reply needs text",
		"reply a\n---\n---\nfail b":             "script line 3: turn 2 has no steps",
		"reply a\nbash {\"command\":\"pwd\"}\n": "script line 2: bash needs a description",
		"bash {\"command\":\"pwd\",\"description\":\"   \"}\n":              "script line 1: bash needs a description",
		"bash {\"command\":\" \",\"description\":\"Show the directory\"}\n": "script line 1: bash needs a command",
	} {
		if err := Check(script); err == nil || err.Error() != want {
			t.Errorf("Check(%q) = %v, want %q", script, err, want)
		}
	}
}

func TestTurnNRunsBlockNAndStreamsEachReplyWithFakeUsage(t *testing.T) {
	session := open(t, "reply one\n---\nreply two\nreply three\n")

	got := collect(t, session, 2)

	if len(got) != 5 || got[0].Text != "two" || got[0].CallID != "scripted-1" || got[2].Text != "three" || got[3].RuntimeMessageID != "scripted-2" {
		t.Fatalf("got %+v", got)
	}
	completed := got[3]
	if completed.Type != runner.MessageCompleted || completed.Usage != fakeUsage || completed.StopReason != "end_turn" || completed.Model != "scripted" {
		t.Errorf("got %+v", completed)
	}
	result := got[4]
	if result.Type != runner.TurnResult || *result.RuntimeCostUSD != 0.02 || *result.RuntimeAPIDurationMs != 200 || result.StopReason != "end_turn" {
		t.Errorf("got %+v", result)
	}
	result = collect(t, session, 2)[4]
	if *result.RuntimeCostUSD != 0.04 || *result.RuntimeAPIDurationMs != 400 {
		t.Errorf("the second run's totals are %v and %v, want running totals", *result.RuntimeCostUSD, *result.RuntimeAPIDurationMs)
	}
}

// meeting is a host whose calls each wait for the others.
type meeting struct{ all sync.WaitGroup }

func (m *meeting) Started(int) {}

func (m *meeting) Bash(_ context.Context, call protocol.BashCall) (protocol.BashResult, error) {
	m.all.Done()
	m.all.Wait()
	return protocol.BashResult{Stdout: call.Command}, nil
}

func TestCallsInAnArrayRunAtTheSameTimeAndAStreamedReplyComesByWords(t *testing.T) {
	host := &meeting{}
	host.all.Add(2)
	script := `bash [{"command":"a","description":"A"},{"command":"b","description":"B"}]` + "\nreply-stdout\nstream one two\n"
	session, err := Runtime{}.Open(t.Context(), protocol.Session{Options: []byte(`{"script":` + quote(script) + `}`)}, host)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, event := range collect(t, session, 1) {
		if event.Type == runner.TextDelta {
			texts = append(texts, event.Text)
		}
	}
	if want := []string{"b", "one ", "two"}; !slices.Equal(texts, want) {
		t.Errorf("got %q, want %q", texts, want)
	}
}

func TestATurnPastTheScriptIsAnError(t *testing.T) {
	session := open(t, "reply one\n")
	if _, err := session.Turn(t.Context(), protocol.TurnInput{TurnNumber: 2}); err == nil || err.Error() != "the script has no turn 2" {
		t.Errorf("got %v", err)
	}
}

func open(t *testing.T, script string) runner.Session {
	t.Helper()
	session, err := Runtime{}.Open(context.Background(), protocol.Session{Model: "scripted", Options: []byte(`{"script":` + quote(script) + `}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func collect(t *testing.T, session runner.Session, turn int) []runner.Event {
	t.Helper()
	return collectWith(t.Context(), t, session, turn)
}

func collectWith(ctx context.Context, t *testing.T, session runner.Session, turn int) []runner.Event {
	t.Helper()
	stream, err := session.Turn(ctx, protocol.TurnInput{TurnNumber: turn})
	if err != nil {
		t.Fatal(err)
	}
	var got []runner.Event
	for event := range stream {
		got = append(got, event)
	}
	return got
}

func quote(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

// stoppingHost stops the turn during its bash call, as a server that stops does.
type stoppingHost struct {
	stop  context.CancelFunc
	calls int
}

func (s *stoppingHost) Started(int) {}

func (s *stoppingHost) Bash(context.Context, protocol.BashCall) (protocol.BashResult, error) {
	s.calls++
	s.stop()
	return protocol.BashResult{ExitCode: 130}, nil
}

func TestATurnStoppedDuringABashCallDoesNothingMore(t *testing.T) {
	const bash = `bash {"command":"true","description":"Do nothing"}` + "\n"
	for name, script := range map[string]string{
		"a reply is next":       bash + "reply never\n",
		"another call is next":  bash + bash,
		"the call was the last": bash,
	} {
		t.Run(name, func(t *testing.T) {
			// Often, because an event that select may send gets through only now and then.
			for range 50 {
				ctx, stop := context.WithCancel(t.Context())
				host := &stoppingHost{stop: stop}
				session, err := Runtime{}.Open(ctx, protocol.Session{Model: "scripted", Options: []byte(`{"script":` + quote(script) + `}`)}, host)
				if err != nil {
					t.Fatal(err)
				}
				if got := collectWith(ctx, t, session, 1); len(got) > 0 || host.calls != 1 {
					t.Fatalf("got %+v and %d bash calls, want no event and 1 call", got, host.calls)
				}
			}
		})
	}
}
