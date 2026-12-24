package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// windowOf has a message typed in the window, whose turn prints the window's ID.
func (s *testServer) windowOf(t *testing.T, a *attached, id string, turn int) string {
	t.Helper()
	a.typeLine("which window")
	return s.windowOfTurn(t, id, turn)
}

func (s *testServer) switchWindow(window, from, to string) error {
	_, err := s.client().Call(s.t.Context(), "POST", "/sessions/"+from+"/events", map[string]any{"type": switchEvent, "payload": switchPayload{to}, "window": window})
	return err
}

func gateLine(path string) string {
	return "bash {\"command\":\"while [ ! -e '" + path + "' ]; do sleep 0.01; done\",\"description\":\"Wait for the gate\"}\n"
}

func openGate(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestASwitchedWindowShowsAndTalksToTheOtherSession(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	gateA, gateB := filepath.Join(s.dir, "a"), filepath.Join(s.dir, "b")
	from := s.newSession(c, printWindows(1)+"---\n"+gateLine(gateA)+"reply first goes on\n")
	to := s.newSession(c, "reply old news\n---\n"+gateLine(gateB)+"reply live news\n---\nreply-input\n")
	say := func(id, text string) {
		t.Helper()
		if _, err := c.Send(t.Context(), id, text); err != nil {
			t.Fatal(err)
		}
	}
	say(to, "one")
	s.await(to, "turn-ended", 1)
	a, b := attach(t, s.env(), from), attach(t, s.env(), from)
	b.waitFor(t, "sessions 2")
	window := s.windowOf(t, a, from, 1)
	a.typeLine("keep going")
	s.await(from, "tool-call-requested", 2)
	say(to, "two")
	s.await(to, "tool-call-requested", 1)

	if err := s.switchWindow(window, from, to); err != nil {
		t.Fatal(err)
	}
	if text := a.waitFor(t, "you: one\n● old news\n", "you: two\n", "Wait for the gate"); strings.Contains(text, "which window") || strings.Contains(text, "keep going") {
		t.Errorf("the first session is still shown:\n%s", text)
	}
	openGate(t, gateB)
	a.waitFor(t, "● live news")
	a.typeLine("three")
	a.waitFor(t, "you: three\n● user: three")
	openGate(t, gateA)
	s.await(from, "turn-ended", 2)
	if text := b.waitFor(t, "● first goes on"); strings.Contains(text, "news") {
		t.Errorf("the other window switched too:\n%s", text)
	}
	if got := s.await(from, "message-received", 2); len(got) != 2 {
		t.Errorf("the first session got %d messages, want 2", len(got))
	}
	if stored, err := c.Call(t.Context(), "GET", "/events", nil); err != nil || strings.Contains(string(stored), "event: "+switchEvent) {
		t.Errorf("the switch is stored, or %v", err)
	}
	later := attach(t, s.env(), from)
	later.waitFor(t, "● first goes on", "sessions 2")

	if _, err := c.Call(t.Context(), "POST", "/sessions/"+from+"/title", map[string]string{"title": "Renamed"}); err != nil {
		t.Fatal(err)
	}
	if err := s.switchWindow(window, from, to); err == nil || !strings.Contains(err.Error(), "isn't showing session "+from) {
		t.Errorf("switching a window that shows another session: %v", err)
	}
	if code, stderr := a.quit("ctrl+c"); code != 0 || stderr != "session "+to+" keeps running; reattach with: hark tui "+to+"\n" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if got, want := a.model.View().WindowTitle, "["+filepath.Base(s.dir)+"] a worker"; got != want {
		t.Errorf("title %q, want %q", got, want)
	}
}

func TestASwitchArrivesAfterAReconnect(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	from, to := s.newSession(c, printWindows(1)), s.newSession(c, "reply-input\n")
	a := attach(t, s.env(), from)
	window := s.windowOf(t, a, from, 1)
	s.shutdown()
	a.waitFor(t, "offline")
	s.start()
	a.wait(t, "reconnection", func(text string) bool { return !strings.Contains(text, "offline") })
	if err := s.switchWindow(window, from, to); err != nil {
		t.Fatal(err)
	}
	a.wait(t, "switch", func(text string) bool { return !strings.Contains(text, "which window") })
	a.typeLine("hello")
	a.waitFor(t, "● user: hello")
	s.await(to, "message-received", 1)
}

func TestTheRestOfTheQueueReachesItsSessionAfterARealSwitch(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	c := s.client()
	to := s.newSession(c, "reply-input\n")
	created, second := make(chan struct{}), make(chan struct{})
	var sends atomic.Int32
	env := s.env()
	env["HARK_SERVER"] = front(t, s, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method != http.MethodPost:
		case r.URL.Path == "/sessions":
			hold(t, created)
		case strings.HasSuffix(r.URL.Path, "/messages") && sends.Add(1) == 2:
			hold(t, second)
		}
		return false
	})
	a := attach(t, env, "--runtime", "scripted", "--script", s.script(printWindows(1)+"---\nreply-input\n---\nreply-input\n---\nreply-input\n"))
	a.waitFor(t, "status: ", "new session")
	for _, text := range []string{"one", "two", "three"} {
		a.typeLine(text)
	}
	a.waitFor(t, "you: three (sending…)")
	close(created)
	var from string
	for deadline := time.Now().Add(waitTimeout); from == ""; time.Sleep(5 * time.Millisecond) {
		list, err := c.Sessions(t.Context())
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("no second session: %v", err)
		}
		for _, l := range list {
			if l.SessionID != to {
				from = l.SessionID
			}
		}
	}
	window := s.windowOfTurn(t, from, 1)
	a.tm.Type("four")
	if err := s.switchWindow(window, from, to); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, "switching to \"a worker\" once the input is empty", "you: three (sending…)")
	a.key("enter")
	a.wait(t, "switch", func(text string) bool { return !strings.Contains(text, "you: ") })
	close(second)
	for i, e := range s.await(from, "message-received", 4) {
		if want := []string{`"one"`, `"two"`, `"three"`, `"four"`}[i]; !strings.Contains(string(e.Data), want) {
			t.Errorf("message %d is %s, want %s", i+1, e.Data, want)
		}
	}
	a.typeLine("for the other")
	if text := a.waitFor(t, "● user: for the other"); strings.Contains(text, "three") {
		t.Errorf("the queue shows in the other session:\n%s", text)
	}
	if got := s.await(to, "message-received", 1); !strings.Contains(string(got[0].Data), `"for the other"`) {
		t.Errorf("the other session got %s", got[0].Data)
	}
}

func TestSwitchingToAForkAndBackShowsEachConversationOnce(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	original := s.newSession(c, printWindows(5))
	a := attach(t, s.env(), original)
	a.typeLine("before the fork")
	window := s.windowOfTurn(t, original, 1)
	fork := s.fork(c, original, "Another way")
	a.typeLine("only in the original")
	s.awaitTurn(t, a, "you: only in the original")

	expect := func(when string, shown, hidden []string) {
		t.Helper()
		text := s.awaitTurn(t, a, shown[len(shown)-1])
		last := 0
		for _, want := range shown {
			if strings.Count(text, want) != 1 || strings.Index(text, want) < last {
				t.Errorf("%s: %q isn't shown once and in order:\n%s", when, want, text)
			}
			last = strings.Index(text, want)
		}
		for _, other := range hidden {
			if strings.Contains(text, other) {
				t.Errorf("%s: %q is shown:\n%s", when, other, text)
			}
		}
	}
	switchTo := func(from, to string) {
		t.Helper()
		if err := s.switchWindow(window, from, to); err != nil {
			t.Fatal(err)
		}
	}
	const point = `· forked here from session "a worker"`

	switchTo(original, fork)
	a.waitFor(t, "you: before the fork", point)
	a.typeLine("in the fork")
	expect("in the fork", []string{"you: before the fork", point, "you: in the fork"}, []string{"only in the original"})
	if got := s.windowOfTurn(t, fork, 1); got != window {
		t.Errorf("a turn typed in the fork has window %q, want %q", got, window)
	}

	switchTo(fork, original)
	expect("back in the original", []string{"you: before the fork", "you: only in the original"}, []string{"forked here", "in the fork"})
	if _, err := c.Send(t.Context(), fork, "while away"); err != nil {
		t.Fatal(err)
	}
	s.await(fork, "turn-ended", 2)

	switchTo(original, fork)
	expect("in the fork again", []string{"you: before the fork", point, "you: in the fork", "you: while away"}, []string{"only in the original"})
	if code, stderr := a.quit("ctrl+c"); code != 0 || !strings.Contains(stderr, "session "+fork+" keeps running") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if got, want := a.model.View().WindowTitle, "["+filepath.Base(s.dir)+"] Another way"; got != want {
		t.Errorf("title %q, want %q", got, want)
	}
}

// awaitTurn waits until the turn of the message shown with the text ended.
func (s *testServer) awaitTurn(t *testing.T, a *attached, text string) string {
	t.Helper()
	return a.wait(t, "the end of the turn of "+text, func(shown string) bool {
		_, after, found := strings.Cut(shown, text)
		return found && strings.Contains(after, "● ok\n· ")
	})
}
