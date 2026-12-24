package main

import (
	"strings"
	"testing"
	"time"
)

func (s *testServer) windowOfTurn(t *testing.T, id string, turn int) string {
	t.Helper()
	s.await(id, "turn-ended", turn)
	_, stdout, _ := strings.Cut(string(s.await(id, "tool-call-completed", turn)[turn-1].Data), `"stdout":"`)
	window, _, _ := strings.Cut(stdout, `"`)
	return window
}

func printWindows(turns int) string {
	turn := "bash {\"command\":\"printf %s \\\"${HARK_WINDOW_ID-unset}\\\"\",\"description\":\"Print the window\"}\nreply ok\n"
	return strings.TrimSuffix(strings.Repeat(turn+"---\n", turns), "---\n")
}

func TestATurnKnowsTheWindowItsMessageWasTypedIn(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	id := s.newSession(c, printWindows(4))
	a, b := attach(t, s.env(), id), attach(t, s.env(), id)
	turn := 0
	windowOf := func(send func()) string {
		t.Helper()
		turn++
		send()
		return s.windowOfTurn(t, id, turn)
	}

	first := windowOf(func() { a.typeLine("one") })
	other := windowOf(func() { b.typeLine("two") })
	if len(first) != 36 || len(other) != 36 || first == other {
		t.Errorf("the windows are %q and %q, want two UUIDs", first, other)
	}
	if got := windowOf(func() {
		if _, err := c.Send(t.Context(), id, "three"); err != nil {
			t.Fatal(err)
		}
	}); got != "unset" {
		t.Errorf("a message from outside a window brings %q", got)
	}

	deliver := func(window string) error {
		_, err := c.Call(t.Context(), "POST", "/sessions/"+id+"/events", map[string]any{"type": "client:note", "payload": map[string]int{}, "window": window})
		return err
	}
	if err := deliver(other); err != nil {
		t.Errorf("an open window can't be reached: %v", err)
	}
	b.quit("ctrl+c")
	for deadline := time.Now().Add(waitTimeout); ; time.Sleep(5 * time.Millisecond) {
		if err := deliver(other); err != nil && strings.Contains(err.Error(), "isn't showing session") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a closed window can still be reached")
		}
	}

	s.shutdown()
	a.waitFor(t, "offline")
	s.start()
	a.wait(t, "reconnection", func(text string) bool { return !strings.Contains(text, "offline") })
	if again := windowOf(func() { a.typeLine("four") }); again != first {
		t.Errorf("after a reconnect the window is %q, want still %q", again, first)
	}
	if err := deliver(first); err != nil {
		t.Errorf("the window can't be reached after a reconnect: %v", err)
	}
}

func TestAForkDoesntInheritTheWindowOfItsOriginal(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	original := s.newSession(c, printWindows(3))
	a := attach(t, s.env(), original)
	a.typeLine("one")
	window := s.windowOfTurn(t, original, 1)
	fork := s.fork(c, original, "")

	if _, err := c.Send(t.Context(), fork, "two"); err != nil {
		t.Fatal(err)
	}
	if got := s.windowOfTurn(t, fork, 1); got != "unset" {
		t.Errorf("the fork's turn has window %q, want none", got)
	}
	b := attach(t, s.env(), fork)
	b.typeLine("three")
	if got := s.windowOfTurn(t, fork, 2); len(got) != 36 || got == window {
		t.Errorf("a message typed in the fork's window brings %q, the original's is %q", got, window)
	}
}
