package claudecode

import (
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hark/harktest"
	"hark/harktest/fakeclaude"
	"hark/runner/protocol"
	"hark/runtimes"
)

func TestMain(m *testing.M) {
	harktest.NoRaceExitSleep()
	if os.Getenv("CLAUDECODE_TEST_FAKE") != "" {
		fakeclaude.Main()
	}
	os.Exit(m.Run())
}

// fakeRuntime runs the fake claude, whose sessions each cost what their recorded results say.
type fakeRuntime struct {
	*Runtime
	t        *testing.T
	dir, cwd string
}

func newFakeRuntime(t *testing.T, env ...string) fakeRuntime {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reply, err := os.ReadFile("../../cmd/hark/testdata/claude/reply.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	f := fakeRuntime{t: t, dir: t.TempDir(), cwd: t.TempDir()}
	f.script(strings.Repeat(string(reply)+"\n", 6))
	f.Runtime = New(Config{Path: program, ConfigDir: filepath.Join(f.dir, "config"), Env: append(env, "CLAUDECODE_TEST_FAKE=1", "FAKE_CLAUDE_DIR="+f.dir)})
	return f
}

func (f fakeRuntime) script(lines string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "script.jsonl"), []byte(lines), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f fakeRuntime) open(resume protocol.Resume) runtimes.Session {
	f.t.Helper()
	s, err := f.Open(f.t.Context(), protocol.Session{SessionID: "s", Model: "opus", Effort: "default", Cwd: f.cwd, SystemPrompt: "prompt", Resume: resume}, noHost{})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { s.Close() })
	return s
}

// say runs a turn, and returns the binding it reported, if any, and its result.
func (f fakeRuntime) say(s runtimes.Session, text string, missed ...protocol.MissedTurn) (*runtimes.Event, runtimes.Event) {
	f.t.Helper()
	stream, err := s.Turn(f.t.Context(), protocol.TurnInput{TurnID: "t", TurnNumber: 9, Missed: missed, Messages: []protocol.InputMessage{{From: "user", Text: text}}})
	if err != nil {
		f.t.Fatal(err)
	}
	return f.drain(stream)
}

func (f fakeRuntime) drain(stream <-chan runtimes.Event) (*runtimes.Event, runtimes.Event) {
	f.t.Helper()
	var bound *runtimes.Event
	var result runtimes.Event
	timeout := time.After(30 * time.Second)
	for {
		select {
		case e, open := <-stream:
			switch {
			case !open:
				return bound, result
			case e.Type == runtimes.SessionBound:
				bound = &e
			case e.Type == runtimes.TurnResult:
				result = e
			}
		case <-timeout:
			f.t.Fatal("the turn did not end")
		}
	}
}

// prompts are the texts of each prompt that a session's transcript holds.
func (f fakeRuntime) prompts(id string) [][]string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "config", "projects", "w", id+".jsonl"))
	if err != nil {
		f.t.Fatal(err)
	}
	var prompts [][]string
	for line := range strings.Lines(string(data)) {
		var l userLine
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			f.t.Fatal(err)
		}
		if l.Type != "user" {
			continue
		}
		var texts []string
		for _, block := range l.Message.Content {
			texts = append(texts, block.Text)
		}
		prompts = append(prompts, texts)
	}
	return prompts
}

func (f fakeRuntime) assertPrompts(id string, want ...[]string) {
	f.t.Helper()
	if got := f.prompts(id); !slices.EqualFunc(got, want, slices.Equal) {
		f.t.Errorf("%s holds %q, want %q", id, got, want)
	}
}

func assertBound(t *testing.T, bound *runtimes.Event, start, copyOf string) {
	t.Helper()
	if bound == nil || bound.Start != start || bound.CopyOf != copyOf || bound.RuntimeSessionID == copyOf || bound.RuntimeSessionID == "" {
		t.Fatalf("bound %+v, want start %q and a copy of %q", bound, start, copyOf)
	}
}

func TestATurnOnACopyLeavesTheOriginalAsItWas(t *testing.T) {
	f := newFakeRuntime(t)
	first := f.open(protocol.Resume{RuntimeSessionID: "none"})
	bound, _ := f.say(first, "hi")
	assertBound(t, bound, "new", "")
	original := bound.RuntimeSessionID

	second := f.open(protocol.Resume{RuntimeSessionID: original, Start: "copy", Copy: true, Checkpoint: "unused"})
	bound, _ = f.say(second, "to the copy")
	assertBound(t, bound, "copy", original)
	if again, _ := f.say(second, "to the copy again"); again != nil {
		t.Errorf("the copy was bound again: %+v", again)
	}
	f.say(first, "to the original")
	f.assertPrompts(original, []string{"hi"}, []string{"to the original"})
	f.assertPrompts(bound.RuntimeSessionID, []string{"hi"}, []string{"to the copy"}, []string{"to the copy again"})
}

func TestTheFirstPromptBeginsWithTheNoteThenTheEarlierTurns(t *testing.T) {
	missed := []protocol.MissedTurn{{Number: 3, Note: "Lost.", Messages: []protocol.InputMessage{{From: "user", Text: "lost"}}}}
	undelivered := missedContent(missed)[0].Text
	for name, tc := range map[string]struct {
		resume protocol.Resume
		refuse bool
		start  string
		want   []string
	}{
		"resumed as it was":                 {protocol.Resume{}, false, "", []string{undelivered, "hi"}},
		"a copy with a note":                {protocol.Resume{Start: "copy", Copy: true}, false, "copy", []string{"note", undelivered, "hi"}},
		"a copy with a briefing":            {protocol.Resume{Start: "replacement", Copy: true, Briefing: "briefing"}, false, "replacement", []string{"note", "briefing", "hi"}},
		"resumed with a briefing":           {protocol.Resume{Start: "replacement", Briefing: "briefing"}, false, "replacement", []string{"note", "briefing", "hi"}},
		"a refused copy, from a checkpoint": {protocol.Resume{Start: "copy", Copy: true, Checkpoint: "checkpoint"}, true, "checkpoint", []string{"note", "checkpoint", "hi"}},
		"a refused copy, with no history":   {protocol.Resume{Start: "copy", Copy: true}, true, "new", []string{"note", undelivered, "hi"}},
	} {
		t.Run(name, func(t *testing.T) {
			var env []string
			if tc.refuse {
				env = append(env, "FAKE_CLAUDE_REFUSE_RESUME=1")
			}
			f := newFakeRuntime(t, env...)
			first := f.open(protocol.Resume{RuntimeSessionID: "none"})
			bound, _ := f.say(first, "earlier")
			first.Close()
			original := bound.RuntimeSessionID

			resume := tc.resume
			resume.RuntimeSessionID, resume.Note, resume.Before = original, "note", 9
			bound, _ = f.say(f.open(resume), "hi", missed...)
			id, copyOf := original, ""
			if resume.Copy && !tc.refuse {
				copyOf = original
			}
			if bound != nil {
				id = bound.RuntimeSessionID
			}
			if tc.start != "" && (bound == nil || bound.Start != tc.start || bound.CopyOf != copyOf) || tc.start == "" && bound != nil {
				t.Errorf("bound %+v, want start %q and a copy of %q", bound, tc.start, copyOf)
			}
			if got := f.prompts(id); !slices.Equal(got[len(got)-1], tc.want) {
				t.Errorf("got %q, want %q", got[len(got)-1], tc.want)
			}
		})
	}
}

func TestATurnInterruptedWhileACopyStartsLeavesItsNoteToTheNext(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	f := newFakeRuntime(t, "FAKE_CLAUDE_START_AFTER="+ready)
	transcripts := filepath.Join(f.dir, "config", "projects", "w")
	if err := os.MkdirAll(transcripts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(transcripts, "original.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := f.open(protocol.Resume{RuntimeSessionID: "original", Start: "copy", Copy: true, Note: "note"})
	stream, err := s.Turn(t.Context(), protocol.TurnInput{TurnID: "t", Messages: []protocol.InputMessage{{From: "user", Text: "stopped"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ready, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bound, result := f.drain(stream)
	if bound != nil || result.Received {
		t.Errorf("bound %+v with result %+v, want neither a binding nor a received turn", bound, result)
	}
	bound, _ = f.say(s, "next")
	assertBound(t, bound, "copy", "original")
	f.assertPrompts("original")
	f.assertPrompts(bound.RuntimeSessionID, []string{"note", "next"})
}

func TestACopysTurnReportsWhatItCostWhateverItsTotalStartsFrom(t *testing.T) {
	const used, saved = 0.0010906000000000002, 0.0209866
	near := func(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-9 }
	for name, tc := range map[string]struct {
		exited bool
		from   float64
	}{
		"the original's claude exited":     {true, saved},
		"the original's claude still runs": {false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeRuntime(t)
			first := f.open(protocol.Resume{RuntimeSessionID: "none"})
			bound, _ := f.say(first, "hi")
			if tc.exited {
				first.Close()
			}
			s := f.open(protocol.Resume{RuntimeSessionID: bound.RuntimeSessionID, Start: "copy", Copy: true})
			bound, one := f.say(s, "one")
			_, two := f.say(s, "two")
			s.Close()
			_, three := f.say(f.open(protocol.Resume{RuntimeSessionID: bound.RuntimeSessionID}), "three")
			for i, result := range []runtimes.Event{one, two, three} {
				total := tc.from + float64(i+1)*used
				if !near(result.TurnCostUSD, used) || !near(result.RuntimeCostUSD, total) {
					t.Errorf("turn %d: cost %s and total %s, want %v and %v", i+1, show(result.TurnCostUSD), show(result.RuntimeCostUSD), used, total)
				}
			}
		})
	}
}

func show(cost *float64) string {
	if cost == nil {
		return "none"
	}
	return fmt.Sprint(*cost)
}

func TestAResultsOwnCostIsReadLeniently(t *testing.T) {
	for name, tc := range map[string]struct {
		models string
		want   string
	}{
		"two models":   {`,"model_usage_since_last_result":{"a":{"costUSD":0.25},"b":{"costUSD":0.5}}`, "0.75"},
		"nothing used": {`,"model_usage_since_last_result":{}`, "0"},
		"not given":    {``, "none"},
		"another form": {`,"model_usage_since_last_result":[1]`, "none"},
	} {
		t.Run(name, func(t *testing.T) {
			got := newTranslator("m").result([]byte(`{"type":"result","subtype":"success","stop_reason":"end_turn","total_cost_usd":5` + tc.models + `}`))
			result := got[len(got)-1]
			if show(result.TurnCostUSD) != tc.want || show(result.RuntimeCostUSD) != "5" || result.Errors != nil {
				t.Errorf("got %+v, want the turn's cost %s and no error", result, tc.want)
			}
		})
	}
}
