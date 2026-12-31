package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// codes is what a look's escape sequence holds between its brackets and its m.
func codes(l look) string { return strings.TrimSuffix(strings.TrimPrefix(l.sgr(), "\x1b["), "m") }

var boxEdge, boxFill = codes(look{fg: defaultTheme.box.fill}), codes(look{bg: defaultTheme.box.fill})

func boxRows(t *testing.T, m *model) []string {
	t.Helper()
	rows := screenRows(t, m)
	return rows[m.view.Height()+len(m.alertRows()) : len(rows)-1]
}

func TestTheInputIsABoxLikeTheBands(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	rows := boxRows(t, m)
	if len(rows) != 3 {
		t.Fatalf("an empty input's box is %d rows, want 3: %q", len(rows), rows)
	}
	if got := ansi.Strip(rows[0]); got != strings.Repeat("▄", m.width) || !strings.Contains(rows[0], boxEdge) {
		t.Errorf("the top row is %q (%q)", got, rows[0])
	}
	if got := ansi.Strip(rows[2]); got != strings.Repeat("▀", m.width) || !strings.Contains(rows[2], boxEdge) {
		t.Errorf("the bottom row is %q (%q)", got, rows[2])
	}
	input := rows[1]
	if got := ansi.Strip(input); ansi.StringWidth(got) != m.width || !strings.HasPrefix(got, " Message") || strings.Contains(got, "┃") {
		t.Errorf("the input row is %q", got)
	}
	if tail := input[strings.LastIndex(input, boxFill+"m")+len(boxFill)+1:]; strings.TrimSpace(ansi.Strip(tail)) != "" || ansi.StringWidth(ansi.Strip(tail)) == 0 {
		t.Errorf("the input row doesn't end in the box's fill: %q", input)
	}
	if strings.Contains(strings.Join(rows, ""), "┃") {
		t.Error("the old bar is still drawn")
	}
}

func TestTheInputTextStartsInColumnTwoAndWrapsAtWidthMinusTwo(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	m.messages(1, 10)
	for range 60 {
		m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	}
	rows := boxRows(t, m)
	var got []int
	for _, row := range rows[1 : len(rows)-1] {
		text := ansi.Strip(row)
		if ansi.StringWidth(text) != 30 || !strings.HasPrefix(text, " x") {
			t.Errorf("an input row isn't full width with its text in column 2: %q", text)
		}
		got = append(got, strings.Count(text, "x"))
	}
	if want := []int{28, 28, 4}; !slices.Equal(got, want) {
		t.Errorf("the rows hold %v x's, want %v: the text wraps at width-2, leaving an empty column", got, want)
	}
	if !strings.Contains(strings.Join(rows[1:len(rows)-1], ""), "\x1b[7;") {
		t.Error("the cursor isn't drawn")
	}
}

func TestResizingRedrawsTheBoxAndTheConversationKeepsItsEnd(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 30)
	m.typeLines(3)
	for _, size := range [][2]int{{80, 24}, {50, 18}, {30, 12}, {100, 30}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		rows := boxRows(t, m)
		if want := m.input.Height() + 2; len(rows) != want {
			t.Fatalf("%v: the box is %d rows, want %d", size, len(rows), want)
		}
		for i, row := range rows {
			if ansi.StringWidth(ansi.Strip(row)) != size[0] {
				t.Errorf("%v: box row %d is %d wide", size, i, ansi.StringWidth(ansi.Strip(row)))
			}
		}
		if got := m.view.Height(); got != size[1]-1-len(rows) {
			t.Errorf("%v: the conversation is %d rows, want %d", size, got, size[1]-1-len(rows))
		}
		if !m.view.AtBottom() {
			t.Errorf("%v: the conversation lost its end", size)
		}
	}
}

func TestSelectingInTheConversationStillMapsRowsWithABoxBelow(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 14})
	m.messages(1, 3)
	m.typeLines(3)
	last := m.view.Height() - 1
	m.Update(tea.MouseClickMsg{X: 2, Y: last + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseClickMsg{X: 2, Y: m.height - 1, Button: tea.MouseLeft})
	if m.sel.dragging {
		t.Fatal("a click on the box or the status bar started a selection")
	}
	rows := strings.Split(ansi.Strip(m.view.View()), "\n")
	row := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "message 3") })
	if row < 0 {
		t.Fatalf("no row with message 3: %q", rows)
	}
	dragCopy(t, m, 0, row, 39, row)
	if want := []string{"message 3"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

// greyOnly is whether a row is drawn with no paint but the status bar's grey: on the terminal's own background, not
// faint.
func greyOnly(row string) bool {
	on, off, _ := strings.Cut(colored.status("x"), "x")
	return on != "" && !strings.Contains(strings.NewReplacer(on, "", off, "").Replace(row), "\x1b[")
}

func TestTheStatusBarIsGreyAndKeepsAColumnOnEachSide(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.messages(1, 5)
	for _, width := range []int{80, 40, 24} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
		m.holdNotice(strings.Repeat("z", 100))
		rows := screenRows(t, m)
		last := rows[len(rows)-1]
		if !greyOnly(last) {
			t.Errorf("at %d the status bar isn't grey only: %q", width, last)
		}
		last = ansi.Strip(last)
		if ansi.StringWidth(last) != width || !strings.HasPrefix(last, " ") || strings.HasPrefix(last, "  ") || !strings.HasSuffix(last, " ") {
			t.Errorf("at %d: %q", width, last)
		}
		if got := ansi.StringWidth(strings.TrimRight(last, " ")); got > width-1 {
			t.Errorf("at %d the text reaches column %d, past the margin", width, got)
		}
	}
}
