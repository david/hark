//go:build live

package claudetest_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	client "github.com/david/hark/hark-client"
)

func startLive(t *testing.T) *realServer {
	t.Helper()
	model := os.Getenv("HARK_TEST_LIVE_MODEL")
	if model == "" {
		model = "haiku"
	}
	s := startReal(t, model, nil)
	t.Logf("claude keeps this test's transcripts under ~/.claude/projects, in the folder for %s", s.dir)
	return s
}

func TestLiveReply(t *testing.T) {
	s := startLive(t)
	session := s.newSession()
	s.send(session, "Reply with the single word ready, and nothing else.")
	events := s.await(session, "turn-ended.v1", 1)
	assertReply(t, events)
	if strings.TrimSpace(s.lastReply(session)) == "" {
		t.Error("the reply is empty")
	}
}

// TestLiveSystemPrompt checks that hark's system prompt, which replaces Claude Code's, works on a subscription login and
// is followed: only hark's prompt mentions the marker word.
func TestLiveSystemPrompt(t *testing.T) {
	s := startLive(t)
	session := s.newSessionWith("When someone asks for the marker word, reply with exactly PELICAN.")
	s.send(session, "What is the marker word? Reply with that one word.")
	events := s.await(session, "turn-ended.v1", 1)
	assertReply(t, events)
	if reply := s.lastReply(session); !strings.Contains(reply, "PELICAN") {
		t.Errorf("the reply %q doesn't follow hark's system prompt", reply)
	}
}

func TestLiveBash(t *testing.T) {
	s := startLive(t)
	retry(t, func() error {
		session := s.newSession()
		s.send(session, "Run `echo hi` with the bash tool, then reply done.")
		events := s.await(session, "turn-ended.v1", 1)
		_, completed := toolCalls(events)
		if len(completed) == 0 {
			return fmt.Errorf("%w: no bash call", errModel)
		}
		if completed[0]["exitCode"] != float64(0) || completed[0]["stdout"] != "hi\n" {
			t.Errorf("the call completed with %v", completed[0])
		}
		assertReply(t, events)
		return nil
	})
}

func TestLiveLargeOutput(t *testing.T) {
	s := startLive(t)
	retry(t, func() error {
		session := s.newSession()
		s.send(session, "Run `head -c 200000 /dev/zero | tr '\\0' a` with the bash tool, then reply done.")
		events := s.await(session, "turn-ended.v1", 1)
		_, completed := toolCalls(events)
		if len(completed) == 0 {
			return fmt.Errorf("%w: no bash call", errModel)
		}
		stdout, _ := completed[0]["stdout"].(string)
		if !strings.Contains(s.lines(), `\"stdout\":\"`+stdout[:100]) || len(stdout) != 200000 {
			t.Errorf("claude's tool result is not hark's whole result (%d bytes recorded)", len(stdout))
		}
		return nil
	})
}

func TestLiveCache(t *testing.T) {
	s := startLive(t)
	session := s.newSession()
	s.send(session, "Reply with the single word one.")
	s.await(session, "turn-ended.v1", 1)
	s.send(session, "Reply with the single word two.")
	events := s.await(session, "turn-ended.v1", 2)
	var last map[string]any
	for _, e := range events {
		if e.Type == "assistant-message-completed.v1" {
			last = e.Data
		}
	}
	if read, _ := last["usage"].(map[string]any)["cacheReadTokens"].(float64); read <= 0 {
		t.Errorf("the second turn read nothing from the cache: %v", last["usage"])
	}
}

func TestLiveResume(t *testing.T) {
	s := startLive(t)
	session := s.newSession()
	s.send(session, "Remember the word heron. Reply with the single word ok.")
	events := s.await(session, "turn-ended.v1", 1)
	assertReply(t, events)
	s.restart()
	s.send(session, "Which word did I ask you to remember? Reply with that one word.")
	events = s.await(session, "turn-ended.v1", 2)
	if last := events[len(events)-1]; last.Data["reason"] != "completed" {
		t.Fatalf("the turn after the restart ended with %v", last.Data)
	}
	if n := count(events, "runtime-session-bound.v1"); n != 1 {
		t.Errorf("got %d bindings, want 1", n)
	}
}

func TestLiveCompact(t *testing.T) {
	t.Run("idle", testLiveCompactIdle)
	t.Run("queued", testLiveCompactQueued)
}

// testLiveCompactIdle checks what hark-claude-compact relies on: that /compact works the way it launches claude, that the
// copy reads the live session's cache though another process launched it, and that the copy is resumed from its summary
// while the original stays as it was. It is one session with three short turns and one compaction. The turns before that
// end with small messages, so it should read almost all of the cache: after a last model call that answered large tool
// results, it would read it only up to just before those.
func testLiveCompactIdle(t *testing.T) {
	s := startLive(t)
	session := s.newSession()
	filler := strings.Repeat("The quick brown fox jumps over the lazy dog by the old mill. ", 600)
	s.send(session, "Remember the word heron. End every reply with the word over. Ignore this filler: "+filler+"Reply with the single word ok.")
	s.await(session, "turn-ended.v1", 1)
	s.send(session, "Reply with the single word two.")
	events := s.await(session, "turn-ended.v1", 2)
	assertReply(t, events)
	cached := 0.0
	for _, e := range events {
		if usage, ok := e.Data["usage"].(map[string]any); ok && e.Type == "assistant-message-completed.v1" {
			cached = usage["cacheReadTokens"].(float64) + usage["cacheCreationTokens"].(float64)
		}
	}
	original := s.transcript(bindings(events)[0]["runtimeSessionId"].(string))
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}

	s.compact(session)
	events, copied := s.awaitCompacted(session, 2)
	usage := copied["usage"].(map[string]any)
	read := usage["cacheReadTokens"].(float64)
	if read < 0.8*cached {
		t.Errorf("the compaction read %v tokens from the cache; the live session had %v there", read, cached)
	}
	cost := copied["costUsd"].(float64)
	if cost <= 0 {
		t.Errorf("the compaction cost %v", cost)
	}
	t.Logf("the compaction used %v and cost $%.4f; the live session had %v tokens in the cache", usage, cost, cached)
	// Its claude still runs, and may add to its own transcript, but the compaction must not have changed it.
	after, err := os.ReadFile(original)
	if err != nil || !bytes.HasPrefix(after, before) || strings.Contains(string(after[len(before):]), "/compact") {
		t.Errorf("the original's transcript changed during the compaction, %v", err)
	}

	s.send(session, "Which word did I ask you to remember? Reply with that one word, and what I told you to end replies with. Don't run any commands.")
	events = s.await(session, "turn-ended.v1", 3)
	assertReply(t, events)
	reply := strings.ToLower(s.lastReply(session))
	if !strings.Contains(reply, "heron") || !strings.Contains(reply, "over") {
		t.Errorf("the reply %q on the copy doesn't know the word and the instruction", reply)
	}
	bound := bindings(events)
	if len(bound) != 2 || bound[1]["start"] != "replacement" || bound[1]["runtimeSessionId"] != copied["content"].(map[string]any)["runtimeSessionId"] {
		t.Errorf("the session was bound with %v, want new, then the copy", bound)
	}
	turn := events[len(events)-1].Data["costUsd"].(float64)
	if turn <= 0 || turn > 0.1 {
		t.Errorf("the turn on the copy cost $%v", turn)
	}
	t.Logf("the turn on the copy cost $%.4f", turn)
}

func bindings(events []storedEvent) []map[string]any {
	var bound []map[string]any
	for _, e := range events {
		if e.Type == "runtime-session-bound.v1" {
			bound = append(bound, e.Data)
		}
	}
	return bound
}

// testLiveCompactQueued compacts during a turn with a message queued, so the fork starts milliseconds after that turn
// ends. Were Claude to save the turn's last reply later than that, the fork would lack it and the catch-up would leave
// it out too. It is a race, so run it more than once.
func testLiveCompactQueued(t *testing.T) {
	s := startLive(t)
	session := s.newSession()
	s.send(session, "Run `sleep 5` with bash. Then invent a nonsense word and reply with only that word.")
	events := s.events(session)
	for count(events, "tool-call-requested.v1") == 0 {
		if count(events, "turn-ended.v1") > 0 {
			t.Fatalf("the first turn ended without a bash call: %v", events[len(events)-1].Data)
		}
		time.Sleep(50 * time.Millisecond)
		events = s.events(session)
	}
	s.compact(session)
	s.send(session, "Remember the word egret. Run `sleep 5` with bash, then reply ok.")
	events, copied := s.awaitCompacted(session, 2)
	assertReply(t, events)

	received, started, ended := positions(events, "message-received.v1"), positions(events, "turn-started.v1"), positions(events, "turn-ended.v1")
	if len(received) != 2 || len(started) != 2 || received[1] > ended[0] {
		t.Fatalf("the second message was not queued during the first turn: messages at %v, turns from %v to %v", received, started, ended)
	}
	word, before := "", ""
	for _, e := range events {
		if e.Position > ended[0] {
			break
		}
		if text, ok := e.Data["text"].(string); ok && e.Type == "assistant-text-appended.v1" {
			word += text
		}
		if e.Type == "tool-call-completed.v1" {
			before, word = before+word, ""
		}
	}
	word = strings.ToLower(strings.Trim(word, " \n.!\"'*`"))
	if !regexp.MustCompile(`^[\pL-]{3,}$`).MatchString(word) || strings.Contains(strings.ToLower(before), word) {
		t.Fatalf("the first turn's last reply %q is not one word, new in it", word)
	}
	compacting := positions(events, "run-started.v1")
	if copied["upTo"] != float64(ended[0]) {
		t.Errorf("the compaction covers up to %v, want the first turn's end at %d", copied["upTo"], ended[0])
	}
	if len(compacting) != 1 || compacting[0] > started[1] {
		t.Errorf("compactions started at %v, want one before the second turn's start at %d", compacting, started[1])
	}

	s.send(session, "Which word did you invent, and which word did I ask you to remember? Don't run any commands.")
	events = s.await(session, "turn-ended.v1", 3)
	assertReply(t, events)
	reply := strings.ToLower(s.lastReply(session))
	for _, want := range []string{word, "egret"} {
		if !strings.Contains(reply, want) {
			t.Errorf("the reply %q on the fork doesn't know %q", reply, want)
		}
	}
	asked := positions(events, "turn-started.v1")[2]
	for _, called := range positions(events, "tool-call-requested.v1") {
		if called > asked {
			t.Error("the last turn ran a command, so the words may come from the log rather than from the fork")
		}
	}

	replies, prompts := s.copiedToFork(copied["content"].(map[string]any)["runtimeSessionId"].(string))
	if !strings.Contains(replies, word) {
		t.Errorf("the fork was made before claude saved the reply %q; it had the replies %q", word, replies)
	}
	t.Logf("egret, from the queued message, was in the fork before its compaction: %t", strings.Contains(prompts, "egret"))
	cost := copied["costUsd"].(float64)
	for _, e := range events {
		if e.Type == "turn-ended.v1" {
			cost += e.Data["costUsd"].(float64)
		}
	}
	t.Logf("%d requests, one of them the compaction; $%.4f", count(events, "assistant-message-completed.v1")+1, cost)
}

func positions(events []storedEvent, eventType string) []int64 {
	var found []int64
	for _, e := range events {
		if e.Type == eventType {
			found = append(found, e.Position)
		}
	}
	return found
}

func (s *realServer) compact(session string) {
	s.t.Helper()
	if _, err := s.c.Compact(s.t.Context(), session); err != nil {
		s.t.Fatal(err)
	}
}

// awaitCompacted waits for the session's compaction and its nth turn's end, and returns the events and
// the context-replaced event's data.
func (s *realServer) awaitCompacted(session string, turns int) ([]storedEvent, map[string]any) {
	s.t.Helper()
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		events := s.events(session)
		var copied map[string]any
		for _, e := range events {
			switch e.Type {
			case "run-ended.v1":
				if e.Data["exitCode"] != 0.0 {
					s.t.Fatalf("the compaction failed: %v", e.Data)
				}
			case "context-replaced.v1":
				copied = e.Data
			}
		}
		if copied != nil && count(events, "turn-ended.v1") >= turns {
			return events, copied
		}
	}
	s.t.Fatal("no compaction after 5 minutes")
	return nil, nil
}

// transcript is the file that Claude Code keeps a session in.
func (s *realServer) transcript(id string) string {
	s.t.Helper()
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		config = filepath.Join(os.Getenv("HOME"), ".claude")
	}
	paths, _ := filepath.Glob(filepath.Join(config, "projects", "*", id+".jsonl"))
	if len(paths) != 1 {
		s.t.Fatalf("the Claude session %s has transcripts %v under %s, want one", id, paths, config)
	}
	return paths[0]
}

// copiedToFork is the assistant's and the user's text in a fork's transcript before its compaction, in lower case: what
// Claude had saved of the original when it was forked.
func (s *realServer) copiedToFork(fork string) (replies, prompts string) {
	s.t.Helper()
	path := s.transcript(fork)
	data, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		var l struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			continue
		}
		if l.Subtype == "compact_boundary" {
			return strings.ToLower(replies), strings.ToLower(prompts)
		}
		blocks, _ := l.Message.Content.([]any)
		for _, b := range blocks {
			block, _ := b.(map[string]any)
			text, _ := block["text"].(string)
			switch l.Type {
			case "assistant":
				replies += text + "\n"
			case "user":
				prompts += text + "\n"
			}
		}
	}
	s.t.Fatalf("%s has no compact_boundary", path)
	return "", ""
}

// TestLiveRateLimit checks the shape of any rate-limit report Claude makes; it makes one only when something changed.
func TestLiveRateLimit(t *testing.T) {
	s := startLive(t)
	session := s.newSession()
	s.send(session, "Reply with the single word ok.")
	s.await(session, "turn-ended.v1", 1)
	reports := 0
	for line := range strings.Lines(s.lines()) {
		if strings.Contains(line, `"type":"rate_limit_event"`) {
			t.Logf("claude wrote: %s", strings.TrimSpace(line))
			if strings.Contains(line, `"unifiedWindows":{`) {
				reports++
			}
		}
	}
	if reports == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	seen := errors.New("seen")
	err := s.c.Stream(ctx, "/events?follow=1&type=rate-limit-observed", func(f client.Frame) error {
		t.Logf("rate limits: %s", f.Data)
		if !strings.Contains(f.Data, `"utilization":`) {
			t.Errorf("no window in %s", f.Data)
		}
		return seen
	})
	if !errors.Is(err, seen) {
		t.Errorf("claude reported its limits, but a follower got none: %v", err)
	}
}
