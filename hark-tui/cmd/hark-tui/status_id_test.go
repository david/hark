package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
)

const sessionUUID = "11111111-2222-7333-8444-555555555555"

// identified is a session with a full ID, and what its copier was given.
func identified(t *testing.T) (*model, *[]string) {
	t.Helper()
	m, _, _ := clicking(t, 80, 24)
	m.session.SessionID = sessionUUID
	m.conn = ""
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	return m, &copied
}

// clickAt clicks a button at a place, and gives the model what comes of a copy.
func clickAt(m *model, x, y int, button tea.MouseButton) {
	_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: button})
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: button})
	deliver(m, cmd)
}

func deliver(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			deliver(m, c)
		}
	case copiedMsg:
		m.Update(msg)
	}
}

// The first and last columns of the icon and ID: the margin, then the icon, a space and the ID.
const idFrom, idTo = 1, 1 + 2 + len(sessionUUID) - 1

func TestTheStatusBarStartsWithTheSessionsID(t *testing.T) {
	m, _ := identified(t)
	want := " " + idIcon + " " + sessionUUID + "   "
	if row := ansi.Strip(m.statusRow()); !strings.HasPrefix(row, want) {
		t.Errorf("drawn as %q, want it to start with %q", row, want)
	}
	m.conn = "offline"
	if row := ansi.Strip(m.statusRow()); !strings.HasPrefix(row, " "+idIcon+" "+sessionUUID+dotSep+"offline") {
		t.Errorf("the ID isn't first: %q", row)
	}
	if status, want := m.statusText(), "session "+sessionUUID+" · offline   opus · context 100%"; status != want {
		t.Errorf("plain: %q, want %q", status, want)
	}

	m = newModel(t.Context(), &fakeAPI{}, "hark-tui", api.Session{})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if row, status := m.statusRow(), m.statusText(); strings.Contains(row, idIcon) || status != "new session" {
		t.Errorf("a new session shows an ID: %q, plain %q", row, status)
	}
}

func TestANarrowStatusBarDropsTheIDWholeAndChangesNothingElse(t *testing.T) {
	m, _ := identified(t)
	m.conn = "disconnected"
	id, gauge := idIcon+" "+sessionUUID, battery100+" 100%"
	right := "opus · " + gauge
	for width := 100; width >= 0; width-- {
		left, end := "disconnected", ""
		for _, group := range []string{right, gauge} {
			if ansi.StringWidth(left)+groupGap+ansi.StringWidth(group) <= width {
				end = group
				break
			}
		}
		if end != "" && ansi.StringWidth(id+dotSep+left)+groupGap+ansi.StringWidth(right) <= width {
			left = id + dotSep + left
		}
		// As without an ID: the connection is cut before anything on the right shows, and below minCut it is left out.
		if end == "" {
			left = ansi.Truncate(left, width, "…")
		}
		if width < minCut {
			left, end = "", ""
			if ansi.StringWidth(gauge) <= width {
				end = gauge
			}
		}
		want := left
		if end != "" {
			want += strings.Repeat(" ", width-ansi.StringWidth(left)-ansi.StringWidth(end)) + end
		}
		if line := ansi.Strip(m.statusLine(width)); line != want {
			t.Errorf("at %d columns:\ngot  %q\nwant %q", width, line, want)
		}
	}
}

func TestAClickOnTheIDCopiesIt(t *testing.T) {
	for _, x := range []int{idFrom, idFrom + 1, idFrom + 2, idTo} {
		m, copied := identified(t)
		clickAt(m, x, m.height-1, tea.MouseLeft)
		if want := []string{sessionUUID}; !slices.Equal(*copied, want) || m.notice != "copied" {
			t.Errorf("at %d: copied %q, saying %q", x, *copied, m.notice)
		}
	}
	m, _ := identified(t)
	m.copier = func(string) error { return errors.New("boom") }
	clickAt(m, idFrom, m.height-1, tea.MouseLeft)
	if m.notice != "copied with OSC 52 only: boom" {
		t.Errorf("a failing copier: %q", m.notice)
	}
}

func TestOtherClicksCopyNothing(t *testing.T) {
	m, copied := identified(t)
	bar := m.height - 1
	for _, at := range [][2]int{{idFrom - 1, bar}, {idTo + 1, bar}, {79, bar}, {idFrom, bar - 1}} {
		clickAt(m, at[0], at[1], tea.MouseLeft)
	}
	clickAt(m, idFrom, bar, tea.MouseRight)
	clickAt(m, idFrom, bar, tea.MouseMiddle)
	m.say("something")
	clickAt(m, idFrom, bar, tea.MouseLeft)
	if len(*copied) != 0 {
		t.Errorf("copied %q", *copied)
	}

	m, copied = identified(t)
	m.events(appended(1, "one two"))
	multiClick(t, m, 2, 0, 2)
	if m.menu == nil {
		t.Fatal("set up: no menu")
	}
	clickAt(m, idFrom, m.height-1, tea.MouseLeft)
	if len(*copied) != 0 || m.menu != nil {
		t.Errorf("a click on the menu copied %q", *copied)
	}
}

func TestThePointerIsAHandOverTheID(t *testing.T) {
	m, _ := identified(t)
	s := &hovering{t: t, m: m}
	bar := m.height - 1
	s.hover(idFrom-1, bar)
	s.check("before the icon", "")
	s.hover(idFrom, bar)
	s.check("over the icon", handPointer)
	s.hover(idTo, bar)
	s.check("over the end of the ID", "")
	s.hover(idTo+1, bar)
	s.check("past it", normalPointer)
	s.hover(idFrom, bar)
	s.check("back", handPointer)
	s.hover(idFrom, bar-1)
	s.check("above it", normalPointer)
	s.hover(idFrom, bar)
	s.written = nil
	s.send(tea.WindowSizeMsg{Width: 30, Height: 24})
	s.check("too narrow for the ID", normalPointer)
	s.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.check("wide again", handPointer)
	s.send(copiedMsg{})
	s.check("a notice covers it", normalPointer)
}
