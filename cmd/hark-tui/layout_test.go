package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
)

func screenRows(t *testing.T, m *model) []string {
	t.Helper()
	rows := strings.Split(m.View().Content, "\n")
	if len(rows) != m.height {
		t.Fatalf("%d rows on a screen %d high:\n%s", len(rows), m.height, ansi.Strip(m.View().Content))
	}
	if got := m.view.Height() + min(1, len(m.alert())) + m.input.Height() + m.edges() + 1; got != m.height {
		t.Fatalf("conversation, alert, input, its edges and status take %d rows of %d", got, m.height)
	}
	return rows
}

func checkInputThenStatus(t *testing.T, m *model, rows []string) {
	t.Helper()
	last := rows[len(rows)-1]
	if text := ansi.Strip(last); !strings.HasPrefix(text, " ") || !strings.HasSuffix(text, " opus · "+battery100+" 100% ") || !greyOnly(last) || ansi.StringWidth(text) != m.width {
		t.Errorf("the last row isn't the grey status bar, a space in from each side: %q", last)
	}
	below := len(rows) - 1
	if m.edges() > 0 {
		below--
		if got := ansi.Strip(rows[below]); got != strings.Repeat("▀", m.width) {
			t.Errorf("the row above the status bar is %q, want a row of ▀", got)
		}
		if got := ansi.Strip(rows[below-m.input.Height()-1]); got != strings.Repeat("▄", m.width) {
			t.Errorf("the row above the input is %q, want a row of ▄", got)
		}
	}
	var got, want []string
	for _, row := range rows[below-m.input.Height() : below] {
		got = append(got, strings.TrimRight(ansi.Strip(row), " "))
	}
	for _, row := range strings.Split(m.input.View(), "\n") {
		want = append(want, strings.TrimRight(ansi.Strip(row), " "))
	}
	if !slices.Equal(got, want) {
		t.Errorf("the rows above the status bar and the edge are\n%q\nwant the input\n%q", got, want)
	}
}

func checkConversationOnTop(t *testing.T, m *model, rows []string) {
	t.Helper()
	if conv, want := ansi.Strip(strings.Join(rows[:m.view.Height()], "\n")), ansi.Strip(m.view.View()); conv != want || !strings.Contains(conv, "message 30") {
		t.Errorf("the top rows are\n%s\nwant the conversation's end\n%s", conv, want)
	}
}

func TestTheInputIsAboveTheStatusBarOnTheLastRow(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	rows := screenRows(t, m)
	checkInputThenStatus(t, m, rows)
	if m.edges() != 2 {
		t.Errorf("the input has no edges")
	}
	if first := ansi.Strip(rows[len(rows)-2-m.input.Height()]); !strings.Contains(first, "Message") {
		t.Errorf("the input's first row is %q, want its placeholder", first)
	}
	checkConversationOnTop(t, m, rows)
}

func TestTheAlertIsBetweenTheConversationAndTheInput(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	m.Update(streamMsg{feed: m.feed, state: client.Reconnecting, err: errors.New("the stream ended")})
	rows := screenRows(t, m)
	checkInputThenStatus(t, m, rows)
	checkConversationOnTop(t, m, rows)
	if alert := strings.TrimSpace(ansi.Strip(rows[m.view.Height()])); alert != "reconnecting: the stream ended" {
		t.Errorf("the row below the conversation is %q, want the alert", alert)
	}
}

func (m *model) typeLines(n int) {
	for i := 1; i <= n; i++ {
		if i > 1 {
			m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
		}
		for _, r := range fmt.Sprintf("line %d", i) {
			m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
}

func TestAMultiLineMessageGrowsTheInputUpwardAndTheStatusBarStaysLast(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	if m.input.Height() != 1 {
		t.Fatalf("an empty input is %d rows, want 1", m.input.Height())
	}
	m.typeLines(2)
	rows := screenRows(t, m)
	checkInputThenStatus(t, m, rows)
	if m.input.Height() != 2 {
		t.Errorf("2 lines in an input %d rows high", m.input.Height())
	}
	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m.typeLines(3)
	rows = screenRows(t, m)
	checkInputThenStatus(t, m, rows)
	checkConversationOnTop(t, m, rows)
	if m.input.Height() != 5 {
		t.Errorf("5 lines in an input %d rows high", m.input.Height())
	}
	if first := ansi.Strip(rows[m.view.Height()+1]); !strings.Contains(first, "line 1") {
		t.Errorf("the row below the conversation is %q, want the message's first line", first)
	}
	if !m.view.AtBottom() {
		t.Errorf("the conversation lost its end as the input grew")
	}

	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m.typeLines(15)
	rows = screenRows(t, m)
	checkInputThenStatus(t, m, rows)
	if m.input.Height() != inputMaxHeight || len(strings.Split(m.input.Value(), "\n")) != 20 {
		t.Errorf("20 lines: an input %d rows high holding %d lines, want %d rows and every line", m.input.Height(), len(strings.Split(m.input.Value(), "\n")), inputMaxHeight)
	}
	if typing := ansi.Strip(rows[len(rows)-3]); m.edges() != 2 || !strings.Contains(typing, "line 15") {
		t.Errorf("the row above the bottom edge is %q, want the line being typed", typing)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	rows = screenRows(t, m)
	checkInputThenStatus(t, m, rows)
	if m.input.Height() != 1 || !m.view.AtBottom() {
		t.Errorf("after the send, the input is %d rows high, and the conversation at its end: %v", m.input.Height(), m.view.AtBottom())
	}
}

func TestAGrowingInputKeepsAScrolledConversationWhereItIs(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	m.press("pgup")
	top := ansi.Strip(strings.SplitN(m.view.View(), "\n", 2)[0])
	m.typeLines(8)
	if got := ansi.Strip(strings.SplitN(m.view.View(), "\n", 2)[0]); got != top || m.view.AtBottom() {
		t.Errorf("the input grew and the conversation's top row went from %q to %q", top, got)
	}
	m.input.Reset()
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if got := ansi.Strip(strings.SplitN(m.view.View(), "\n", 2)[0]); got != top {
		t.Errorf("the input shrank and the conversation's top row went from %q to %q", top, got)
	}
}

func TestAShortTerminalKeepsTheStatusBar(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	m.typeLines(12)
	for _, height := range []int{12, 8, 5, 4} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: height})
		rows := screenRows(t, m)
		checkInputThenStatus(t, m, rows)
		if m.view.Height() < 1 {
			t.Errorf("at %d rows, no row for the conversation", height)
		}
		if want := max(1, min(inputMaxHeight, height-2-m.edges())); m.input.Height() != want {
			t.Errorf("at %d rows, the input is %d rows high, want %d: the edges go first", height, m.input.Height(), want)
		}
		m.Update(streamMsg{feed: m.feed, state: client.Reconnecting, err: errors.New("the stream ended")})
		rows = screenRows(t, m)
		checkInputThenStatus(t, m, rows)
		m.Update(streamMsg{feed: m.feed, state: client.Live})
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if m.input.Height() != inputMaxHeight {
		t.Errorf("back at 24 rows, the input is %d rows high, want %d", m.input.Height(), inputMaxHeight)
	}
}

func TestAClickOnTheInputSelectsNothing(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	m.Update(tea.MouseClickMsg{X: 2, Y: m.view.Height(), Button: tea.MouseLeft})
	if m.sel.dragging {
		t.Errorf("a click on the input started a selection")
	}
	m.Update(tea.MouseClickMsg{X: 2, Y: m.view.Height() - 1, Button: tea.MouseLeft})
	if !m.sel.dragging || m.sel.anchor.line != m.view.YOffset()+m.view.Height()-1 {
		t.Errorf("a click on the conversation's last row: %+v", m.sel)
	}
}
