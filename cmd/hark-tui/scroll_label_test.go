package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
)

func (m *model) edgeRow(t *testing.T) string {
	t.Helper()
	return screenRows(t, m)[m.view.Height()+len(m.alertRows())]
}

func (m *model) edgeLabel(t *testing.T) string {
	t.Helper()
	return strings.Trim(ansi.Strip(m.edgeRow(t)), "▄ ")
}

func scrollModel(t *testing.T, width, height int) *model {
	t.Helper()
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.messages(1, 20)
	return m
}

func (m *model) up(lines int) {
	m.atEnd = false
	m.view.ScrollUp(lines)
	m.Update(nil)
}

func TestAtTheEndTheBoxHasNoLabel(t *testing.T) {
	m := scrollModel(t, 60, 12)
	if got := ansi.Strip(m.edgeRow(t)); got != strings.Repeat("▄", 60) {
		t.Errorf("at the end the top edge is %q", got)
	}
	m.Update(tea.MouseClickMsg{X: 2, Y: 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 10, Y: 5, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 10, Y: 5, Button: tea.MouseLeft})
	if !m.sel.shown() || m.atEnd || m.edgeLabel(t) != "" {
		t.Errorf("a selection holding the view at the end: selected %v, at the end %v, label %q", m.sel.shown(), m.atEnd, m.edgeLabel(t))
	}
}

func TestScrollingUpLabelsTheLinesBelowWithoutMovingTheConversation(t *testing.T) {
	m := scrollModel(t, 60, 12)
	height, before := m.view.Height(), screenRows(t, m)
	m.up(1)
	after := screenRows(t, m)
	if got := m.edgeLabel(t); got != "↓ 1 more line · End" {
		t.Errorf("one line up, the label is %q", got)
	}
	// The top rows may hold the message that sticks there.
	if m.view.Height() != height || !slices.Equal(after[5:height], before[4:height-1]) {
		t.Errorf("the conversation moved by other than the line scrolled:\n%s\nwas\n%s", ansi.Strip(strings.Join(after, "\n")), ansi.Strip(strings.Join(before, "\n")))
	}
	row := m.edgeRow(t)
	if plain := ansi.Strip(row); ansi.StringWidth(plain) != 60 || !strings.HasPrefix(plain, "▄▄") || !strings.HasSuffix(plain, "▄▄") || !strings.Contains(row, colored.status("↓ 1 more line · End")) {
		t.Errorf("the labelled edge is %q", row)
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if got, want := m.edgeLabel(t), "↓ 4 more lines · End"; got != want {
		t.Errorf("after the wheel the label is %q, want %q", got, want)
	}
	if strings.Contains(m.statusText(), "↓") {
		t.Errorf("the status bar repeats the label: %q", m.statusText())
	}
}

func TestNewOutputTurnsTheLabelAmberAndTheViewStaysPut(t *testing.T) {
	m := scrollModel(t, 60, 12)
	m.up(3)
	offset := m.view.YOffset()
	m.messages(21, 24)
	below := len(m.lines) - offset - m.view.Height()
	want := fmt.Sprintf("↓ new messages · %d more lines · End", below)
	if m.view.YOffset() != offset || below <= 3 || m.edgeLabel(t) != want || !strings.Contains(m.edgeRow(t), colored.warning(want)) {
		t.Errorf("after new output the view is at %d, was %d, and the edge is %q, want %q in amber", m.view.YOffset(), offset, m.edgeRow(t), want)
	}
}

func TestTheLabelGoesAwayAtTheEnd(t *testing.T) {
	for name, back := range map[string]func(*model){
		"End":      func(m *model) { m.press("end") },
		"Ctrl-End": func(m *model) { m.press("ctrl+end") },
		"the wheel": func(m *model) {
			for range 3 {
				m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
			}
		},
	} {
		m := scrollModel(t, 60, 12)
		m.press("pgup")
		m.messages(21, 21)
		if m.edgeLabel(t) == "" {
			t.Fatalf("%s: set up: no label", name)
		}
		for !m.view.AtBottom() {
			back(m)
		}
		if got := m.edgeLabel(t); got != "" {
			t.Errorf("%s: back at the end the label is %q", name, got)
		}
	}
}

func TestWithTextInTheInputTheLabelNamesCtrlEnd(t *testing.T) {
	m := scrollModel(t, 60, 12)
	m.up(5)
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if got := m.edgeLabel(t); got != "↓ 5 more lines · Ctrl-End" {
		t.Errorf("with a draft the label is %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := m.edgeLabel(t); got != "↓ 5 more lines · End" {
		t.Errorf("with the input empty again the label is %q", got)
	}
}

func TestANarrowWindowShortensTheLabel(t *testing.T) {
	m := scrollModel(t, 60, 12)
	m.up(5)
	m.messages(21, 21)
	for width := 60; width >= 4; width-- {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
		row := ansi.Strip(m.edgeRow(t))
		if ansi.StringWidth(row) != width {
			t.Errorf("at %d columns the edge is %d wide: %q", width, ansi.StringWidth(row), row)
		}
		below := len(m.lines) - m.view.YOffset() - m.view.Height()
		long := fmt.Sprintf("↓ new messages · %d more lines · End", below)
		middle := fmt.Sprintf("↓ %d more lines · End", below)
		short := fmt.Sprintf("↓ %d · End", below)
		least := fmt.Sprintf("↓ %d", below)
		want := ""
		for _, form := range []string{least, short, middle, long} {
			if ansi.StringWidth(form)+4 <= width {
				want = form
			}
		}
		if got := m.edgeLabel(t); got != want {
			t.Errorf("at %d columns the label is %q, want %q", width, got, want)
		}
	}
}

func TestAWindowTooShortForEdgesLabelsTheStatusBar(t *testing.T) {
	m := scrollModel(t, 80, 4)
	m.Update(streamMsg{state: client.Live})
	if m.edges() != 0 || strings.Contains(m.statusText(), "↓") {
		t.Fatalf("set up: %d edges, status %q", m.edges(), m.statusText())
	}
	m.up(1)
	last := func() string { rows := screenRows(t, m); return rows[len(rows)-1] }
	if row := ansi.Strip(last()); !strings.HasPrefix(row, " ↓ 1 more line · End ") || !strings.Contains(m.statusText(), "↓ 1 more line · End") {
		t.Errorf("the status bar is %q, plain %q", row, m.statusText())
	}
	m.messages(21, 21)
	want := fmt.Sprintf("↓ new messages · %d more lines · End", len(m.lines)-m.view.YOffset()-m.view.Height())
	if !strings.Contains(last(), colored.warning(want)) {
		t.Errorf("the status bar lacks %q in amber: %q", want, last())
	}
	m.Update(tea.WindowSizeMsg{Width: 12, Height: 4})
	short := fmt.Sprintf("↓ %d · End", len(m.lines)-m.view.YOffset()-m.view.Height())
	if row := strings.TrimSpace(ansi.Strip(last())); row != short {
		t.Errorf("narrow, the status bar is %q, want %q", row, short)
	}
	m.press("end")
	if strings.Contains(ansi.Strip(last()), "↓") {
		t.Errorf("at the end the status bar still has the label: %q", last())
	}
}
