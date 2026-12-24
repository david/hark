package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

const noWindow = "error: no window to switch: HARK_WINDOW_ID is set only in a turn that a message typed in hark tui started"

// switchTurns are turns that each switch the window to the session whose ID is in s.dir/target, and reply with what the
// command printed and its exit status. before goes in front of the command.
func (s *testServer) switchTurns(turns int, before string) string {
	command := before + " TEST_QUIT_GRACE=1s hark-tui switch $(cat '" + s.dir + "/target') 2>&1; echo exit $?"
	turn := `bash {"command":"` + strings.ReplaceAll(command, `"`, `\"`) + `","description":"Switch the window"}` + "\nreply-stdout\n"
	return strings.TrimSuffix(strings.Repeat(turn+"---\n", turns), "---\n")
}

func (s *testServer) target(id string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, "target"), []byte(id), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// expectReply checks what the agent's command printed in the session's nth turn.
func (s *testServer) expectReply(t *testing.T, id string, n int, want string) {
	t.Helper()
	s.await(id, "turn-ended", n)
	got := string(s.await(id, "assistant-text-appended", n)[n-1].Data)
	if want := `"text":"` + strings.NewReplacer(`"`, `\"`, "\n", `\n`).Replace(want) + `\n"`; !strings.Contains(got, want) {
		t.Errorf("turn %d replied %s, want %s", n, got, want)
	}
}

func switched(id string) string {
	return `{"sessionId":"` + id + "\",\"delivered\":true}\nexit 0"
}

func TestAnAgentSwitchesTheWindowTypedInAndTheOtherAgentSwitchesItBack(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	c := s.client()
	from := s.newSession(c, s.switchTurns(1, "")+"---\nreply-input\n---\nreply-input\n")
	to := s.newSession(c, s.switchTurns(1, ""))
	var refuse atomic.Bool
	env := s.env()
	env["HARK_SERVER"] = front(t, s, func(w http.ResponseWriter, r *http.Request) bool {
		if !refuse.Load() || r.Method != http.MethodPost {
			return false
		}
		http.Error(w, "out of order", http.StatusServiceUnavailable)
		return true
	})
	a, b := attach(t, env, from), attach(t, s.env(), from)
	a.waitFor(t, "sessions 2")
	refuse.Store(true)
	a.typeLine("keep me")
	a.waitFor(t, "you: keep me (not sent: ")
	refuse.Store(false)

	s.target(to)
	a.typeLine("show me the other")
	s.expectReply(t, from, 1, switched(to))
	a.wait(t, "switch", func(text string) bool {
		return !strings.Contains(text, "you: ") && strings.Contains(text, "unsent message in \"a worker\"")
	})
	b.waitFor(t, "you: show me the other", "exit 0")

	s.target(from)
	a.typeLine("go back")
	s.expectReply(t, to, 1, switched(from))
	a.waitFor(t, "you: keep me (not sent: ", "you: show me the other", "exit 0")
	b.typeLine("typed meanwhile")
	a.waitFor(t, "● user: typed meanwhile")
	// While the window is still catching up, Ctrl-R asks to be pressed again.
	unsent := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return strings.Contains(a.text, "not sent")
	}
	for deadline := time.Now().Add(waitTimeout); unsent() && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		a.tm.Send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	}
	if text := a.waitFor(t, "● user: keep me"); strings.Contains(text, "not sent") || strings.Contains(text, "unsent") {
		t.Errorf("got:\n%s", text)
	}
	if got := s.await(from, "message-received", 3); !strings.Contains(string(got[2].Data), `"keep me"`) {
		t.Errorf("the first session got %s", got[2].Data)
	}
	if got := s.await(to, "message-received", 1); len(got) != 1 || !strings.Contains(string(got[0].Data), `"go back"`) {
		t.Errorf("the other session got %v", got)
	}
}

func TestATurnSwitchesTheWindowItsMessageCameFromEvenIfTheUserTypesInAnother(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	gate := filepath.Join(s.dir, "gate")
	from := s.newSession(c, gateLine(gate)+s.switchTurns(1, "")+"---\nreply-input\n")
	to := s.newSession(c, "reply-input\n")
	s.target(to)
	a, b := attach(t, s.env(), from), attach(t, s.env(), from)
	a.typeLine("show me the other")
	s.await(from, "tool-call-requested", 1)
	b.typeLine("something else")
	s.await(from, "message-received", 2)
	openGate(t, gate)

	b.waitFor(t, "● user: something else")
	a.wait(t, "switch", func(text string) bool { return !strings.Contains(text, "show me") })
	b.waitFor(t, "you: show me the other")
}

func TestASwitchIsRefusedWhenThereIsNoSuchWindowOrSession(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	from := s.newSession(c, s.switchTurns(3, ""))
	const gone = "00000000-0000-7000-8000-000000000099"
	a := attach(t, s.env(), from)

	s.target(gone)
	a.typeLine("show me one that doesn't exist")
	s.expectReply(t, from, 1, "error: session "+gone+" not found\nexit 1")
	s.target("nope")
	a.typeLine("show me nonsense")
	s.expectReply(t, from, 2, "error: invalid session ID \"nope\"\nexit 1")
	a.waitFor(t, "you: show me nonsense")
	s.target(from)
	if _, err := c.Send(t.Context(), from, "from outside a window"); err != nil {
		t.Fatal(err)
	}
	s.expectReply(t, from, 3, noWindow+"\nexit 1")
}

func TestASwitchToASessionThatCouldntSwitchTheWindowBackIsRefused(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	from, to := s.newSession(c, s.switchTurns(3, "")), s.newSession(c, s.switchTurns(2, ""))
	stopped := func(id, status string) string {
		return "error: session " + id + " is " + status + ", so its agent couldn't switch the window back; hark tui " + id + " in another window shows it\nexit 1"
	}
	a := attach(t, s.env(), from)
	for n, status := range []string{"killed", "archived"} {
		other := s.newSession(c, "reply unused\n")
		s.post(c, "/sessions/"+other+map[string]string{"killed": "/kill", "archived": "/archive"}[status])
		s.target(other)
		a.typeLine("show me the " + status + " one")
		s.expectReply(t, from, n+1, stopped(other, status))
	}
	s.target(to)
	a.typeLine("show me the live one")
	s.expectReply(t, from, 3, switched(to))
	a.wait(t, "switch", func(text string) bool { return !strings.Contains(text, "show me") })

	s.target(from)
	s.post(c, "/sessions/"+from+"/archive")
	a.typeLine("go back")
	s.expectReply(t, to, 1, stopped(from, "archived"))
	s.post(c, "/sessions/"+from+"/kill")
	a.typeLine("go back anyway")
	s.expectReply(t, to, 2, stopped(from, "killed"))
	a.waitFor(t, "you: go back anyway", "exit 1")
}

func TestASwitchOfAClosedWindowFails(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	gate, id := filepath.Join(s.dir, "gate"), filepath.Join(s.dir, "window")
	// The runtime runs the calls one by one, so the window is noted, then closed, then switched.
	from := s.newSession(c, "bash {\"command\":\"printf %s $HARK_WINDOW_ID > '"+id+"'\",\"description\":\"Note the window\"}\n"+gateLine(gate)+s.switchTurns(1, ""))
	to := s.newSession(c, "reply unused\n")
	s.target(to)
	a := attach(t, s.env(), from)
	a.typeLine("show me the other")
	s.await(from, "tool-call-requested", 2)
	window := readFile(t, id)
	a.quit("ctrl+c")
	for deadline := time.Now().Add(waitTimeout); ; time.Sleep(5 * time.Millisecond) {
		if err := c.SendToWindow(t.Context(), window, from, "client:ping", struct{}{}); err != nil && strings.Contains(err.Error(), "isn't showing session") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the window still counts as open")
		}
	}
	openGate(t, gate)
	s.expectReply(t, from, 1, "error: window "+window+" isn't showing session "+from+": it was closed, shows another session, or is reconnecting; try again in a few seconds\nexit 1")
}

func TestOnlyTheAgentOfTheSessionShownSwitchesAWindow(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	from := s.newSession(c, printWindows(1))
	a := attach(t, s.env(), from)
	window := s.windowOf(t, a, from, 1)
	// With its own ID the window isn't showing it, and with the other session's ID its token gives it away.
	stranger := s.newSession(c, s.switchTurns(1, "HARK_WINDOW_ID="+window)+"---\n"+s.switchTurns(1, "HARK_WINDOW_ID="+window+" HARK_SESSION_ID="+from))
	s.target(stranger)
	for n, want := range []string{
		"error: window " + window + " isn't showing session " + stranger + ": it was closed, shows another session, or is reconnecting; try again in a few seconds\nexit 1",
		"error: a session can send events only to windows that show it: --session must be the calling session\nexit 1",
	} {
		if _, err := c.Send(t.Context(), stranger, "take it"); err != nil {
			t.Fatal(err)
		}
		s.expectReply(t, stranger, n+1, want)
	}
	a.typeLine("still here")
	s.await(from, "message-received", 2)
}

func TestSwitchTellsWhatItNeeds(t *testing.T) {
	t.Parallel()
	const id = "00000000-0000-7000-8000-000000000001"
	inSession := map[string]string{"HARK_SESSION_ID": id, "HARK_WINDOW_ID": "11111111-1111-4111-8111-111111111111", "HARK_SERVER": "/nonexistent/hark.sock"}
	for _, test := range []struct {
		env            map[string]string
		args           []string
		code           int
		stdout, stderr string
	}{
		{inSession, []string{"switch"}, 2, "", "error: hark tui switch wants one session ID\n\n" + usage},
		{inSession, []string{"switch", id, id}, 2, "", "error: hark tui switch wants one session ID\n\n" + usage},
		{inSession, []string{"switch", "--now"}, 2, "", "error: hark tui switch wants one session ID\n\n" + usage},
		{inSession, []string{"switch", "--help"}, 0, usage, ""},
		{inSession, []string{"switch", id}, 1, "", "error: no hark server at /nonexistent/hark.sock (start one with: hark server run)\n"},
		{map[string]string{"HARK_SESSION_ID": id}, []string{"switch", id}, 1, "", noWindow + "\n"},
		{nil, []string{"switch", id}, 1, "", "error: only a session's agent can switch a window: HARK_SESSION_ID isn't set\n"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(test.args, environment{getenv: func(name string) string { return test.env[name] }, stdout: &stdout, stderr: &stderr, timeout: requestTimeout})
		if code != test.code || stdout.String() != test.stdout || stderr.String() != test.stderr {
			t.Errorf("%q: exit %d, stdout %q, stderr %.200q", test.args, code, stdout.String(), stderr.String())
		}
	}
	first, _, _ := strings.Cut(usage, "\n")
	if !strings.HasPrefix(first, "hark tui: ") || !strings.Contains(first, "hark tui switch ID") {
		t.Errorf("hark --help lists %q, which doesn't name the command", first)
	}
}
