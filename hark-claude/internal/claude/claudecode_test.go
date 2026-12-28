package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
)

func TestClaudeGetsTheServersEnvironmentWithoutHarksOwnAndSettingsThatWouldChangeIt(t *testing.T) {
	r := New(Config{BaseEnv: []string{"PATH=/bin", "HARK_SESSION_TOKEN=secret", "HARK_SERVER_TOKEN=secret", "HARK_SERVER=/s", "CLAUDE_CODE_SIMPLE=1", "CLAUDE_CODE_EFFORT_LEVEL=max", "MCP_TOOL_TIMEOUT=5", "CLAUDE_CODE_ENTRYPOINT=cli", "PWD=/w", "SHLVL=2", "_=/bin/x", "HOME=/h"}, Env: []string{"ANTHROPIC_BASE_URL=http://x"}})
	env := r.env()
	for _, want := range []string{"PATH=/bin", "HOME=/h", "ANTHROPIC_BASE_URL=http://x", "ENABLE_TOOL_SEARCH=false"} {
		if !slices.Contains(env, want) {
			t.Errorf("%s is missing from %q", want, env)
		}
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "HARK_") || strings.HasPrefix(entry, "CLAUDE_CODE_SIMPLE=") || strings.HasPrefix(entry, "CLAUDE_CODE_EFFORT_LEVEL=") || strings.HasPrefix(entry, "MCP_TOOL_TIMEOUT=") || strings.HasPrefix(entry, "CLAUDE_CODE_ENTRYPOINT=") || strings.HasPrefix(entry, "PWD=") || strings.HasPrefix(entry, "SHLVL=") || strings.HasPrefix(entry, "_=") {
			t.Errorf("%s reached claude", entry)
		}
	}
}

func TestVersionsBefore2_1_248AreRefused(t *testing.T) {
	for version, ok := range map[string]bool{"2.1.248": true, "2.1.332": true, "2.10.0": true, "3.0.0": true, "2.1.247": false, "2.1.100": false, "1.9.999": false} {
		if err := checkVersion(version); (err == nil) != ok {
			t.Errorf("checkVersion(%q) = %v", version, err)
		}
	}
	if err := checkVersion(""); err == nil || !strings.Contains(err.Error(), "did not report its version") {
		t.Errorf("got %v", err)
	}
}

func TestAPIErrorsAreReworded(t *testing.T) {
	status := func(n int) *int { return &n }
	for _, c := range []struct {
		result resultLine
		want   []string
	}{
		{resultLine{Subtype: "success", Result: "done"}, nil},
		{resultLine{Subtype: "success", IsError: true, Result: "Not logged in · Please run /login", APIErrorStatus: status(401)}, []string{"Not logged in · Run `claude auth login` in a terminal"}},
		{resultLine{Subtype: "success", IsError: true, Result: "API Error", APIErrorStatus: status(500)}, []string{"Anthropic returned HTTP 500. Claude Code exhausted its retries. Try again shortly."}},
		{resultLine{Subtype: "error_during_execution", IsError: true, Errors: []string{"a", "b"}}, []string{"a\nb"}},
		{resultLine{Subtype: "error_max_turns", IsError: true}, []string{"Claude Code could not finish its reply"}},
	} {
		if got := resultErrors(c.result); !reflect.DeepEqual(got, c.want) {
			t.Errorf("resultErrors(%+v) = %q, want %q", c.result, got, c.want)
		}
	}
}

func TestAModelCallCompletesWithItsMergedUsageAndTheLastFramesUUID(t *testing.T) {
	tr := newTranslator("opus")
	var got []runner.Event
	for _, raw := range []string{
		`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_start","message":{"id":"msg_1","model":"claude-x","usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":1}}}}`,
		`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}}`,
		`{"type":"stream_event","parent_tool_use_id":"toolu_1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"subagent"}}}`,
		`{"type":"assistant","parent_tool_use_id":null,"uuid":"u-1","message":{"id":"msg_1","content":[{"type":"text","text":"Hello"}]}}`,
		`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}}`,
		`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_stop","index":0}}`,
		`{"type":"assistant","parent_tool_use_id":null,"uuid":"u-2","message":{"id":"msg_1","content":[{"type":"tool_use"}]}}`,
		`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":3,"output_tokens":20,"cache_creation_input_tokens":7}}}`,
		`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_stop"}}`,
	} {
		var l line
		l.raw = []byte(raw)
		l.Type = map[bool]string{true: "assistant", false: "stream_event"}[strings.Contains(raw, `"type":"assistant"`)]
		got = append(got, tr.translate(l)...)
	}
	want := []runner.Event{
		{Type: runner.TextDelta, CallID: "msg_1", Kind: runner.KindText, Text: "Hel"},
		{Type: runner.TextDelta, CallID: "msg_1", Kind: runner.KindText, Text: "lo"},
		{Type: runner.BlockEnded, CallID: "msg_1"},
		{Type: runner.MessageCompleted, CallID: "msg_1", RuntimeMessageID: "u-2", Model: "claude-x", StopReason: "tool_use",
			Usage: protocol.Usage{InputTokens: 10, OutputTokens: 20, CacheReadTokens: 5, CacheCreationTokens: 7}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestACallThatNeverStreamedTakesItsTextFromItsFramesAndCompletesAtTheResult(t *testing.T) {
	tr := newTranslator("opus")
	var l line
	l.Type, l.raw = "assistant", []byte(`{"type":"assistant","parent_tool_use_id":null,"uuid":"u-1","message":{"id":"msg_1","model":"m","stop_reason":"end_turn","usage":{"input_tokens":4},"content":[{"type":"text","text":"Hi"}]}}`)
	got := tr.translate(l)
	got = append(got, tr.result([]byte(`{"type":"result","subtype":"success","stop_reason":"end_turn","total_cost_usd":0.5,"duration_api_ms":12}`))...)
	if len(got) != 4 || got[0].Text != "Hi" || got[2].Type != runner.MessageCompleted || got[2].RuntimeMessageID != "u-1" || got[2].Usage.InputTokens != 4 {
		t.Fatalf("got %+v", got)
	}
	if result := got[3]; result.Type != runner.TurnResult || *result.RuntimeCostUSD != 0.5 || *result.RuntimeAPIDurationMs != 12 || result.Errors != nil {
		t.Errorf("got %+v", result)
	}
}

func TestTheResultReportsTheContextWindowOfTheLastCompletedRequestsModel(t *testing.T) {
	for _, c := range []struct {
		name, modelUsage string
		want             int64
	}{
		{"exact key", `{"m-small":{"contextWindow":200000},"m":{"contextWindow":1000000}}`, 1000000},
		{"suffixed key", `{"m-small":{"contextWindow":200000},"m[1m]":{"contextWindow":1000000}}`, 1000000},
		{"canonical model", `{"m-small":{"contextWindow":200000},"opus":{"contextWindow":1000000,"canonicalModel":"m"}}`, 1000000},
		{"lone entry", `{"opus":{"contextWindow":1000000}}`, 1000000},
		{"no match", `{"m-small":{"contextWindow":200000},"opus":{"contextWindow":1000000}}`, 0},
		{"no window", `{"m":{}}`, 0},
		{"no usage", `{}`, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTranslator("opus")
			var l line
			l.Type, l.raw = "assistant", []byte(`{"type":"assistant","parent_tool_use_id":null,"uuid":"u-1","message":{"id":"msg_1","model":"m","stop_reason":"end_turn","usage":{"input_tokens":4},"content":[{"type":"text","text":"Hi"}]}}`)
			tr.translate(l)
			got := tr.result([]byte(`{"type":"result","subtype":"success","stop_reason":"end_turn","modelUsage":` + c.modelUsage + `}`))
			var windows []runner.Event
			for _, e := range got {
				if e.Type == runner.ContextWindow {
					windows = append(windows, e)
				}
			}
			switch {
			case c.want == 0 && len(windows) != 0:
				t.Errorf("got %+v, want no context window", windows)
			case c.want != 0 && (len(windows) != 1 || windows[0].Model != "m" || windows[0].ContextWindow != c.want):
				t.Errorf("got %+v, want model m with %d", windows, c.want)
			case got[len(got)-1].Type != runner.TurnResult:
				t.Errorf("got %+v, want the turn result last", got)
			}
		})
	}
}

func TestMessagesFromOtherSessionsSayWhoSentThem(t *testing.T) {
	got := newUserLine(protocol.TurnInput{TurnID: "t-1", Messages: []protocol.InputMessage{
		{From: "user", Text: "hi"},
		{From: "session:00000000-0000-7000-8000-000000000009", Text: "done"},
		{From: "schedule:job:check-passed", Text: "go on"},
	}}, nil)
	want := []contentBlock{{Type: "text", Text: "hi"}, {Type: "text", Text: "Message from session:00000000-0000-7000-8000-000000000009:\n\ndone"}, {Type: "text", Text: "Message from schedule:job:check-passed:\n\ngo on"}}
	if got.UUID != "t-1" || !got.ClientComposed || !reflect.DeepEqual(got.Message.Content, want) {
		t.Errorf("got %+v", got)
	}
}

func TestEachImageFollowsItsMessageAfterItsTag(t *testing.T) {
	got := newUserLine(protocol.TurnInput{TurnID: "t-1", Messages: []protocol.InputMessage{
		{From: "user", Text: "compare [image 2] and [image 5]", Images: []protocol.InputImage{
			{Number: 2, MediaType: "image/png", Data: []byte("png")},
			{Number: 5, MediaType: "image/jpeg", Data: []byte("jpg")},
		}},
	}}, nil)
	line, err := json.Marshal(got.Message.Content)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"text","text":"compare [image 2] and [image 5]"},` +
		`{"type":"text","text":"The next image is [image 2]."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"cG5n"}},` +
		`{"type":"text","text":"The next image is [image 5]."},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"anBn"}}]`
	if string(line) != want {
		t.Errorf("got %s\nwant %s", line, want)
	}
}

func fakeExecutable(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAClaudeThatExitsBeforeInitializeIsARefusal(t *testing.T) {
	r := New(Config{Path: fakeExecutable(t, "echo 'No conversation found' >&2; exit 1"), BaseEnv: []string{}})
	for range 50 {
		s := &session{rt: r, spec: protocol.Session{Cwd: t.TempDir()}, host: noHost{}}
		_, err := s.startProc(t.Context(), r, start{sessionID: "x", resume: true})
		if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "No conversation found") {
			t.Fatalf("got %v, want a refusal with claude's stderr", err)
		}
	}
}

type groupHost struct {
	noHost
	groups []int
}

func (h *groupHost) Started(group int) { h.groups = append(h.groups, group) }

// The server ends this group when the runner dies, or two claudes could be on one session.
func TestTheHostIsToldClaudesProcessGroup(t *testing.T) {
	host := &groupHost{}
	s := &session{rt: New(Config{Path: fakeExecutable(t, "exec sleep 60"), BaseEnv: []string{}}), spec: protocol.Session{Cwd: t.TempDir()}, host: host}
	p, err := s.spawn(s.rt, start{sessionID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.stop(0)
	group, err := syscall.Getpgid(p.cmd.Process.Pid)
	if err != nil || group == syscall.Getpgrp() || !slices.Equal(host.groups, []int{group}) {
		t.Errorf("it was told %v, want claude's own group %d, %v", host.groups, group, err)
	}
}

func TestStoppingAClaudeThatStoppedReadingDoesNotWaitForAStuckWrite(t *testing.T) {
	s := &session{rt: New(Config{Path: fakeExecutable(t, "exec sleep 60"), BaseEnv: []string{}}), spec: protocol.Session{Cwd: t.TempDir()}, host: noHost{}}
	p, err := s.spawn(s.rt, start{sessionID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() { written <- p.write(map[string]string{"text": strings.Repeat("x", 8<<20)}) }()
	time.Sleep(100 * time.Millisecond)

	stopped := make(chan struct{})
	go func() {
		p.stop(0)
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("stop waited for the stuck write")
	}
	if err := <-written; err == nil {
		t.Error("the stuck write succeeded")
	}
}

func TestTheErrorTextIsValidWhereverItIsCut(t *testing.T) {
	for _, end := range []string{"", "a", "ab"} {
		var tail tail
		tail.Write([]byte(strings.Repeat("…", stderrTail) + end))

		if got := tail.text(); !utf8.ValidString(got) || !strings.HasSuffix(got, "……"+end) {
			t.Errorf("after %q: valid %t, ends with %q", end, utf8.ValidString(got), got[len(got)-8:])
		}
	}
}

func TestABashInputNeedsACommandAndADescription(t *testing.T) {
	for input, want := range map[string]string{
		`{"command":"echo hi"}`:                                  "description is blank",
		`{"command":"echo hi","description":""}`:                 "description is blank",
		`{"command":"echo hi","description":"   "}`:              "description is blank",
		`{"command":" ","description":"Say hi"}`:                 "command is blank",
		`{"command":"echo hi","description":"Say hi","cwd":"/"}`: "unknown object member",
	} {
		if _, err := bashInput(jsontext.Value(input)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("bashInput(%s) = %v, want %q", input, err, want)
		}
	}
	call, err := bashInput(jsontext.Value(`{"command":"rg x src","description":"Search for x"}`))
	if err != nil || call.Command != "rg x src" || call.Description != "Search for x" {
		t.Errorf("got %+v, %v", call, err)
	}
}

type countingHost struct {
	noHost
	calls int
}

func (c *countingHost) Bash(context.Context, protocol.BashCall) (protocol.BashResult, error) {
	c.calls++
	return protocol.BashResult{}, nil
}

func TestABashCallIsRefusedOnceItsClaudeIsGoneOrNoTurnIsOpen(t *testing.T) {
	host := &countingHost{}
	s := &session{rt: New(Config{}), host: host}
	alive := &proc{s: s, done: make(chan struct{})}
	gone := &proc{s: s, done: make(chan struct{})}
	close(gone.done)
	args := jsontext.Value(`{"name":"bash","arguments":{"command":"echo hi","description":"Say hi"}}`)

	s.proc, s.turn = alive, nil
	between := s.call(alive, "r1", "1", args)
	s.proc, s.turn = nil, &turn{}
	dropped := s.call(gone, "r2", "2", args)
	s.proc = alive
	running := s.call(alive, "r3", "3", args)

	if !between.IsError || !dropped.IsError || running.IsError || host.calls != 1 {
		t.Errorf("got %+v, %+v, %+v and %d calls; want only the call in a turn of a live claude to run", between, dropped, running, host.calls)
	}
}

func TestARateLimitReportHasEveryWindowListedAndOneWithNoListIsNone(t *testing.T) {
	for info, want := range map[string]string{
		`{"status":"allowed","rateLimitType":"five_hour","unifiedWindows":{"seven_day":{"utilization":0.18,"resetsAt":200},"five_hour":{"utilization":0.42,"resetsAt":100}}}`: `[{"name":"five_hour","utilization":0.42,"resetsAt":100},{"name":"seven_day","utilization":0.18,"resetsAt":200}]`,
		`{"status":"allowed","rateLimitType":"seven_day","unifiedWindows":{"seven_day":{"status":"allowed"}}}`:                                                                `[{"name":"seven_day"}]`,
		`{"status":"allowed","unifiedWindows":{}}`:                         `[]`,
		`{"status":"rejected","rateLimitType":"five_hour","resetsAt":100}`: "",
	} {
		got := ""
		for _, e := range newTranslator("opus").rateLimit([]byte(`{"rate_limit_info":` + info + `}`)) {
			data, err := json.Marshal(e.RateLimits)
			if err != nil {
				t.Fatal(err)
			}
			got += string(data)
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", info, got, want)
		}
	}
}
