//go:build local

package claudetest_test

import (
	"encoding/json/v2"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startLocal(t *testing.T) *realServer {
	t.Helper()
	conn, err := net.DialTimeout("tcp", "localhost:11434", 2*time.Second)
	if err != nil {
		t.Skip("Ollama is not reachable on localhost:11434")
	}
	conn.Close()
	model := os.Getenv("HARK_TEST_LOCAL_MODEL")
	if model == "" {
		model = "inkling-2-mini"
	}
	config := t.TempDir()
	s := startReal(t, model, []string{
		"ANTHROPIC_BASE_URL=http://localhost:11434",
		"ANTHROPIC_AUTH_TOKEN=ollama",
		"ANTHROPIC_API_KEY=",
		"CLAUDE_CONFIG_DIR=" + config,
	})
	s.configDir = config
	return s
}

func TestLocalReply(t *testing.T) {
	s := startLocal(t)
	retry(t, func() error {
		session := s.newSession()
		s.send(session, "Reply with the single word ready, and nothing else.")
		events := s.await(session, "turn-ended.v1", 1)
		assertReply(t, events)
		if strings.TrimSpace(s.lastReply(session)) == "" {
			t.Error("the reply is empty")
		}
		return nil
	})
}

// TestLocalBash's recording makes the fixtures turn.jsonl, a bash turn and then a reply in the same claude, and
// turn_resumed.jsonl, a turn in a claude that resumed them after a restart.
func TestLocalBash(t *testing.T) {
	s := startLocal(t)
	retry(t, func() error {
		session := s.newSessionWith("When someone asks for the marker word, reply with exactly PELICAN.")
		s.send(session, "Run `echo hi` with the bash tool, then reply done.")
		events := s.await(session, "turn-ended.v1", 1)
		requested, completed := toolCalls(events)
		if len(completed) == 0 {
			return fmt.Errorf("%w: no bash call", errModel)
		}
		if description, _ := requested[0]["description"].(string); strings.TrimSpace(description) == "" {
			t.Errorf("the call was requested with %v", requested[0])
		}
		if completed[0]["exitCode"] != float64(0) || completed[0]["stdout"] != "hi\n" {
			t.Errorf("the call completed with %v", completed[0])
		}
		assertReply(t, events)
		s.send(session, "What is the marker word?")
		events = s.await(session, "turn-ended.v1", 2)
		if last := events[len(events)-1]; last.Data["reason"] != "completed" {
			t.Errorf("the second turn ended with %v", last.Data)
		}
		s.restart()
		s.send(session, "What did I ask before?")
		events = s.await(session, "turn-ended.v1", 3)
		if last := events[len(events)-1]; last.Data["reason"] != "completed" {
			t.Errorf("the turn after the restart ended with %v", last.Data)
		}
		return nil
	})
}

// TestLocalLargeOutput checks that claude passes on hark's whole result, over its own default MCP output limit. It
// reads claude's tool_result line, which claude writes before the model reads it, then interrupts: a local model takes
// many minutes to read 200 KB.
func TestLocalLargeOutput(t *testing.T) {
	s := startLocal(t)
	retry(t, func() error {
		session := s.newSession()
		s.send(session, "Run exactly this command with the bash tool, as is: head -c 200000 /dev/zero | tr '\\0' a")
		var stdout string
		deadline := time.Now().Add(10 * time.Minute)
		for stdout == "" {
			events := s.events(session)
			if _, completed := toolCalls(events); len(completed) > 0 {
				stdout, _ = completed[0]["stdout"].(string)
				if len(stdout) != 200000 {
					return fmt.Errorf("%w: the command printed %d bytes", errModel, len(stdout))
				}
				break
			}
			if count(events, "turn-ended.v1") > 0 {
				return fmt.Errorf("%w: no bash call", errModel)
			}
			if time.Now().After(deadline) {
				t.Fatal("no bash call after 10 minutes")
			}
			time.Sleep(200 * time.Millisecond)
		}
		defer func() {
			s.interrupt(session)
			s.await(session, "turn-ended.v1", 1)
		}()
		deadline = time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			for line := range strings.Lines(s.lines()) {
				var user struct {
					Type    string `json:"type"`
					Message struct {
						Content []struct {
							Type    string `json:"type"`
							Content []struct {
								Text string `json:"text"`
							} `json:"content"`
						} `json:"content"`
					} `json:"message"`
				}
				if json.Unmarshal([]byte(line), &user) != nil || user.Type != "user" || len(user.Message.Content) == 0 || user.Message.Content[0].Type != "tool_result" {
					continue
				}
				var got struct {
					Stdout string `json:"stdout"`
				}
				if len(user.Message.Content[0].Content) != 1 || json.Unmarshal([]byte(user.Message.Content[0].Content[0].Text), &got) != nil || len(got.Stdout) != len(stdout) {
					continue
				}
				if got.Stdout != stdout {
					t.Errorf("claude's tool_result is not the recorded result: %.300s", line)
				}
				return nil
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Error("claude wrote no tool_result")
		return nil
	})
}

func TestLocalInterrupt(t *testing.T) {
	s := startLocal(t)
	retry(t, func() error {
		session := s.newSession()
		s.send(session, "Run `sleep 60` with the bash tool.")
		deadline := time.Now().Add(10 * time.Minute)
		for {
			events := s.events(session)
			if count(events, "tool-call-requested.v1") > 0 {
				break
			}
			if count(events, "turn-ended.v1") > 0 {
				return fmt.Errorf("%w: no bash call", errModel)
			}
			if time.Now().After(deadline) {
				t.Fatal("no bash call after 10 minutes")
			}
			time.Sleep(200 * time.Millisecond)
		}
		s.interrupt(session)
		events := s.await(session, "turn-ended.v1", 1)
		var order []string
		for _, e := range events {
			switch e.Type {
			case "tool-call-completed.v1":
				if e.Data["exitCode"] != float64(130) {
					t.Errorf("the call completed with %v", e.Data)
				}
				order = append(order, "completed")
			case "turn-ended.v1":
				if e.Data["reason"] != "interrupted" {
					t.Errorf("the turn ended with %v", e.Data)
				}
				order = append(order, "ended")
			}
		}
		if strings.Join(order, " ") != "completed ended" {
			t.Errorf("got %v, want the call's result before the turn's end", order)
		}
		s.send(session, "Reply with the single word ready, and nothing else.")
		events = s.await(session, "turn-ended.v1", 2)
		if last := events[len(events)-1]; last.Data["reason"] != "completed" {
			t.Errorf("the next turn ended with %v", last.Data)
		}
		return nil
	})
}

func boundSession(t *testing.T, events []storedEvent) (string, string) {
	t.Helper()
	for _, e := range events {
		if e.Type == "runtime-session-bound.v1" {
			id, _ := e.Data["runtimeSessionId"].(string)
			turn, _ := e.Data["turnId"].(string)
			return id, turn
		}
	}
	t.Fatal("no runtime-session-bound")
	return "", ""
}

func TestLocalResume(t *testing.T) {
	s := startLocal(t)
	session := s.newSession()
	s.send(session, "Remember the word heron. Reply with the single word ok.")
	events := s.await(session, "turn-ended.v1", 1)
	assertReply(t, events)
	claudeID, _ := boundSession(t, events)

	s.restart()
	s.send(session, "Which word did I ask you to remember? Reply with that one word.")
	events = s.await(session, "turn-ended.v1", 2)
	if last := events[len(events)-1]; last.Data["reason"] != "completed" {
		t.Fatalf("the turn after the restart ended with %v", last.Data)
	}
	if n := count(events, "runtime-session-bound.v1"); n != 1 {
		t.Errorf("got %d bindings, want the first only", n)
	}
	inits := 0
	for line := range strings.Lines(s.lines()) {
		var e struct {
			Type      string `json:"type"`
			Subtype   string `json:"subtype"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && e.Type == "system" && e.Subtype == "init" {
			inits++
			if e.SessionID != claudeID {
				t.Errorf("a claude ran Claude session %s, want %s", e.SessionID, claudeID)
			}
		}
	}
	if inits < 2 {
		t.Errorf("got %d turns' init lines, want one per turn", inits)
	}
	if !strings.Contains(strings.ToLower(s.lastReply(session)), "heron") {
		t.Logf("the model did not recall the word: %q (not an error: wording isn't asserted)", s.lastReply(session))
	}
}

func TestLocalUserUUID(t *testing.T) {
	s := startLocal(t)
	session := s.newSession()
	s.send(session, "Reply with the single word ok.")
	events := s.await(session, "turn-ended.v1", 1)
	claudeID, turn := boundSession(t, events)
	transcripts, _ := filepath.Glob(filepath.Join(s.configDir, "projects", "*", claudeID+".jsonl"))
	if len(transcripts) != 1 {
		t.Fatalf("got transcripts %v", transcripts)
	}
	data, err := os.ReadFile(transcripts[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"uuid":"`+turn+`"`) {
		t.Errorf("the transcript has no message with uuid %s", turn)
	}
}

func TestLocalCheckpoint(t *testing.T) {
	s := startLocal(t)
	session := s.newSession()
	s.send(session, "Remember the word heron. Reply with the single word ok.")
	events := s.await(session, "turn-ended.v1", 1)
	assertReply(t, events)
	claudeID, _ := boundSession(t, events)
	transcripts, _ := filepath.Glob(filepath.Join(s.configDir, "projects", "*", claudeID+".jsonl"))
	if len(transcripts) != 1 {
		t.Fatalf("got transcripts %v", transcripts)
	}

	s.restart()
	if err := os.Remove(transcripts[0]); err != nil {
		t.Fatal(err)
	}
	s.send(session, "Which word did I ask you to remember? Reply with that one word.")
	events = s.await(session, "turn-ended.v1", 2)
	if last := events[len(events)-1]; last.Data["reason"] != "completed" {
		t.Fatalf("the turn after the checkpoint ended with %v", last.Data)
	}
	starts := []string{}
	for _, e := range events {
		if e.Type == "runtime-session-bound.v1" {
			starts = append(starts, e.Data["start"].(string))
		}
	}
	if strings.Join(starts, " ") != "new checkpoint" {
		t.Errorf("got bindings %v, want new then checkpoint", starts)
	}
}
