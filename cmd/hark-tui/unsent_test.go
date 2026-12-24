package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// newest is the rows of the last band of the view.
func (m *model) newest(t *testing.T) []string {
	t.Helper()
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	top := -1
	for i, row := range rows {
		if strings.HasPrefix(row, "▅") {
			top = i
		}
		if top >= 0 && strings.HasPrefix(row, "▀") && i > top {
			if !slices.ContainsFunc(rows[i+1:], func(r string) bool { return strings.HasPrefix(r, "▅") }) {
				return rows[top : i+1]
			}
		}
	}
	t.Fatalf("no band:\n%s", strings.Join(rows, "\n"))
	return nil
}

func TestAMessageBeingSentShowsOnlyTheSpinnerAndItsTextNeverMoves(t *testing.T) {
	for name, running := range map[string]bool{"idle": false, "running": true} {
		m := testModel(t, &fakeAPI{id: "m1"})
		var e events
		if running {
			e.add("turn-started.v1", `{"messageIds":[]}`)
		} else {
			e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
		}
		m.events(e.list...)
		send := m.enter("one\ntwo")
		sending := m.newest(t)
		if got := inside(sending[len(sending)-2]); got != workingFrames[0] {
			t.Errorf("%s: sending, the footer is %q", name, got)
		}
		if got := strings.Join(sending, "\n"); strings.Contains(got, bandIcon) || strings.Contains(got, "sending") {
			t.Errorf("%s: sending:\n%s", name, got)
		}
		text := sending[:len(sending)-2]
		e.add("message-received.v1", `{"messageId":"m1","from":"user","text":"one\ntwo"}`)
		m.events(e.list[1])
		m.Update(result(send))
		if len(m.pending) != 0 {
			t.Fatalf("%s: still being sent", name)
		}
		recorded := m.newest(t)
		want := bandIcon
		if running {
			want += "  queued"
		}
		if got := inside(recorded[len(recorded)-2]); got != want || !slices.Equal(recorded[:len(recorded)-2], text) {
			t.Errorf("%s: recorded: got %q, want %q below %q", name, recorded, want, text)
		}
		if running {
			e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`).add("turn-started.v1", `{"messageIds":["m1"]}`)
			m.events(e.list[2:]...)
			started := m.newest(t)
			if got := inside(started[len(started)-2]); got != bandIcon || !slices.Equal(started[:len(started)-2], text) {
				t.Errorf("%s: started: got %q below %q", name, started, text)
			}
		}
	}
}

func TestTheSpinnerTurnsWhileAMessageIsBeingSentAndThenStops(t *testing.T) {
	m := testModel(t, &fakeAPI{err: errors.New("boom")})
	var e events
	m.events(e.add("session-killed.v1", `{"sessionId":"s1"}`).list...)
	if m.spinning() {
		t.Fatal("set up: spinning already")
	}
	send := m.enter(workingFrames[0])
	if !ticks(send) {
		t.Fatal("sending didn't start the tick")
	}
	_, next := m.Update(m.spin.Tick())
	band := m.newest(t)
	if got := inside(band[1]); got != workingFrames[1]+"  "+workingFrames[0] || next == nil {
		t.Errorf("after a tick, the icon and the text are %q", got)
	}
	m.Update(sentMsg{send: m.pending[0], err: errors.New("boom")})
	if _, next := m.Update(m.spin.Tick()); next != nil {
		t.Error("the tick goes on once the send failed")
	}
	band = m.newest(t)
	if got := inside(band[len(band)-2]); got != bandIcon+"  not sent" {
		t.Errorf("failed, the footer is %q", got)
	}
}

func TestAFailedMessageShowsWhyBetweenTheEmptyRowAndTheFooter(t *testing.T) {
	row := func(text string) string { return "█" + text + strings.Repeat(" ", 28-ansi.StringWidth(text)) + "█" }
	edge := func(r string) string { return strings.Repeat(r, 30) }
	drawn := func(p *pendingSend) []string {
		return strings.Split(ansi.Strip(pendingLine(colored, p, false, 30)), "\n")
	}
	got := drawn(&pendingSend{text: "your message", err: errors.New("session s1 is killed")})
	want := []string{edge("▅"), row("your message"), row(""), row("session s1 is killed"), row(bandIcon + "  not sent"), edge("▀")}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	long := &pendingSend{text: "one\ntwo\nthree\nfour", err: errors.New("first\nsecond\nthird\nfourth")}
	got = drawn(long)
	want = []string{edge("▅"), row("one"), row("two"), row("three…"), row(""), row("first"), row("second"), row("third…"), row(bandIcon + "  not sent"), edge("▀")}
	if !slices.Equal(got, want) {
		t.Errorf("long: got %q, want %q", got, want)
	}
	got = drawn(&pendingSend{text: "hi", err: errors.New("\x1b[31mbad\x1b[0m\tgateway\r\n\x07bell\x00\n\n")})
	want = []string{edge("▅"), row("hi"), row(""), row("bad    gateway"), row(" bell"), row(bandIcon + "  not sent"), edge("▀")}
	if !slices.Equal(got, want) {
		t.Errorf("control characters: got %q, want %q", got, want)
	}
	raw := strings.Split(pendingLine(colored, &pendingSend{text: "hi", err: errors.New("boom")}, false, 30), "\n")
	red := "38;2;251;73;52"
	if fgBefore(t, raw[3], "boom") != red || fgBefore(t, raw[1], "hi") == red || fgBefore(t, raw[4], "not sent") != red {
		t.Errorf("the error doesn't stand out from the text: %q", raw)
	}
}

func TestACopyOfAFailedMessageHoldsOnlyItsText(t *testing.T) {
	for text, want := range map[string]string{"short": "short", "one\ntwo\nthree\nfour": "one\ntwo\nthree"} {
		m := testModel(t, &fakeAPI{err: errors.New("first\nsecond\nthird\nfourth")})
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		m.Update(result(m.enter(text)))
		top := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▅") })
		drag(t, m, 0, top, 79, m.ends[0]-1)
		if want := []string{want}; !slices.Equal(copied, want) {
			t.Errorf("copied %q, want %q", copied, want)
		}
		// From inside the error, there is nothing of the message to copy.
		copied = nil
		drag(t, m, 0, m.ends[0]-4, 79, m.ends[0]-1)
		if len(copied) != 1 || strings.TrimSpace(copied[0]) != "" {
			t.Errorf("from the error: copied %q", copied)
		}
	}
}

func TestANarrowWindowDrawsMessagesBeingSentAndNotSentWithoutOverflowing(t *testing.T) {
	failed := &pendingSend{text: "one two three four five six seven", err: errors.New("session 01234567-89ab-cdef is killed, so nothing more can be sent to it")}
	sending := &pendingSend{text: failed.text}
	m := testModel(t, &fakeAPI{err: failed.err})
	m.Update(result(m.enter(failed.text)))
	m.enter(sending.text)
	for width := range 41 {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		m.Update(m.spin.Tick())
		m.View()
		for _, p := range []*pendingSend{failed, sending} {
			for _, row := range strings.Split(ansi.Strip(pendingLine(colored, p, false, width)), "\n") {
				if ansi.StringWidth(row) != max(width, 3) {
					t.Errorf("at %d, a row is %d wide: %q", width, ansi.StringWidth(row), row)
				}
			}
		}
	}
}
