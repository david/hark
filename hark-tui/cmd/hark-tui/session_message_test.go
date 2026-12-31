package main

import (
	"encoding/json/jsontext"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

const marked = "# Heading\n\nSome **bold**, *italic*, ~~gone~~, `inline code`, a [link](https://example.com/a/long/path) and https://example.com.\n\n" +
	"- a list item that is long enough to wrap onto a second line\n  - nested\n\n1. one\n- [x] done\n\n> a quote\n\n---\n\n" +
	"```go\nif x {\n\ty()\n}\n```\n\n| a | b |\n|---|---|\n| 1 | a longer cell that wraps in a narrow window |\n\n<b>移動する移動する移動する</b>"

func theirs(text string) *conversation.Item {
	return &conversation.Item{Kind: conversation.UserMessage, From: "session:abc", Text: text}
}

func insides(drawn []string) []string {
	var rows []string
	for _, row := range drawn[1 : len(drawn)-1] {
		rows = append(rows, inside(ansi.Strip(row)))
	}
	return rows
}

func cellsOf(rows []string, width int) uv.ScreenBuffer {
	screen := uv.NewScreenBuffer(width, len(rows))
	uv.NewStyledString(strings.Join(rows, "\n")).Draw(screen, screen.Bounds())
	return screen
}

func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == b
	}
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	return ar == br && ag == bg && ab == bb
}

// checkTitledColours holds every cell of a band with a title bar to the colours of its place in it.
func checkTitledColours(t *testing.T, name string, rows []string, width int, c bandLook) {
	t.Helper()
	screen := cellsOf(rows, width)
	k := c.marks
	inks := []color.Color{c.text, c.icon, k.yellow, k.cyan, k.blue, k.green, k.dim}
	inks = slices.DeleteFunc(inks, func(ink color.Color) bool { return ink == nil })
	for y := range rows {
		for x := 0; x < width; x++ {
			cell := screen.CellAt(x, y)
			if cell.Width == 0 {
				continue
			}
			var mark string
			var fg, bg color.Color
			edge := x == 0 || x == width-1
			switch {
			case y == 0:
				mark, fg = "▅", c.title
			case y == 1 && edge:
				mark, fg = "█", c.title
			case y == 1:
				bg = c.title
			case y == 2:
				mark, fg, bg = "▄", c.fill, c.title
			case y == len(rows)-1:
				mark, fg = "▀", c.fill
			case edge:
				mark, fg = "█", c.fill
			default:
				bg = c.fill
			}
			ok := sameColor(cell.Style.Bg, bg)
			if mark != "" {
				ok = ok && cell.Content == mark && sameColor(cell.Style.Fg, fg)
			} else {
				ok = ok && slices.ContainsFunc(inks, func(ink color.Color) bool { return sameColor(cell.Style.Fg, ink) })
			}
			if !ok {
				t.Fatalf("%s at %d: cell %d of row %d is %q in %v on %v: %q", name, width, x, y, cell.Content, cell.Style.Fg, cell.Style.Bg, rows[y])
			}
		}
	}
}

// checkBlockColours holds every cell of a one-row band to a block in the title's colour, from the left edge to a cell
// after the sender's name, and the band's fill right of it.
func checkBlockColours(t *testing.T, name string, rows []string, width, sender int, c bandLook) {
	t.Helper()
	if len(rows) != 3 {
		t.Fatalf("%s at %d: not one row: %q", name, width, rows)
	}
	screen := cellsOf(rows, width)
	// The edge, the icon and its two spaces, the name and a cell.
	block := 1 + 3 + sender + 1
	for x := range width {
		want := c.fill
		if x < block {
			want = c.title
		}
		top, middle, bottom := screen.CellAt(x, 0), screen.CellAt(x, 1), screen.CellAt(x, 2)
		if top.Content != "▅" || !sameColor(top.Style.Fg, want) || top.Style.Bg != nil || bottom.Content != "▀" || !sameColor(bottom.Style.Fg, want) || bottom.Style.Bg != nil {
			t.Fatalf("%s at %d: above or below cell %d isn't %v: %q", name, width, x, want, rows)
		}
		if edge := x == 0 || x == width-1; edge && (middle.Content != "█" || !sameColor(middle.Style.Fg, want)) || !edge && middle.Width > 0 && !sameColor(middle.Style.Bg, want) {
			t.Fatalf("%s at %d: cell %d is %q in %v on %v, want %v", name, width, x, middle.Content, middle.Style.Fg, middle.Style.Bg, want)
		}
	}
	if icon := screen.CellAt(1, 1); icon.Content != noticeIcon || !sameColor(icon.Style.Fg, c.icon) {
		t.Errorf("%s at %d: the icon is %q in %v", name, width, icon.Content, icon.Style.Fg)
	}
	if after, gap := screen.CellAt(block-1, 1), screen.CellAt(block, 1); after.Content != " " || gap.Content != " " || screen.CellAt(block+1, 1).Content == " " {
		t.Errorf("%s at %d: want a cell of each colour between the name and the text: %q", name, width, rows[1])
	}
}

func TestAOneRowMessagesNameIsABlockAtItsLeftWhileItFits(t *testing.T) {
	for _, sender := range []struct{ from, title, name string }{
		{"schedule:job:check-passed", "", "Schedule job: check passed"},
		{"session:abc", "移動 plan", `Session "移動 plan"`},
	} {
		for _, queued := range []bool{false, true} {
			c, details := defaultTheme.other, "14:05"
			if queued {
				c, details = defaultTheme.otherQueued, "queued · 14:05"
			}
			it := atTwoOhFive(&conversation.Item{Kind: conversation.UserMessage, From: sender.from, Text: "hi", Queued: queued})
			name := ansi.StringWidth(sender.name)
			fits := 1 + 3 + name + 2 + len("hi") + footGap + ansi.StringWidth(details) + 1
			for _, width := range []int{fits, fits - 1, fits + 40, 1, name, fits} {
				rows := strings.Split(shortClock().draw(it, width, nil, sender.title), "\n")
				if width >= fits {
					checkBlockColours(t, sender.name, rows, width, name, c)
					continue
				}
				if len(rows) == 3 {
					t.Errorf("%s at %d: one row: %q", sender.name, width, rows)
				}
				checkTitledColours(t, sender.name, rows, max(width, 3), c)
			}
		}
	}
}

func TestAnotherSessionsNameIsABarAboveItsLongMessage(t *testing.T) {
	for _, c := range []struct{ title, bar string }{
		{"", "Session abc"},
		{"planner", `Session "planner"`},
		{"a title that is much longer than the window", `Session "a title that is mu…`},
	} {
		m := testModel(t, &fakeAPI{})
		m.Update(tea.WindowSizeMsg{Width: 30, Height: 30})
		m.events(fromSession(1, "m1", "a message that is too long to share a row with its sender"))
		m.Update(titleMsg{"abc", c.title})
		want := []string{c.bar, strings.Repeat("▄", 30), "a message that is too long", "to share a row with its", "sender", "", noticeIcon + "  12/22/2026 · 2:05 PM"}
		if got := m.block(t); !slices.Equal(got, want) {
			t.Errorf("titled %q: got %q, want %q", c.title, got, want)
		}
		checkTitledColours(t, c.title, m.lines[:m.ends[0]], 30, defaultTheme.other)
	}
}

func TestAnotherSessionsMarkdownIsRendered(t *testing.T) {
	text := "**Done**: `go test` passes.\n\n- a list item that is long enough to wrap onto a second line\n- two\n\n```\nif x {\n\ty\n}\n```"
	rows := strings.Split(colored.draw(theirs(text), 40, nil, "planner"), "\n")
	want := []string{`Session "planner"`, strings.Repeat("▄", 40),
		"Done: go test passes.", "", "· a list item that is long enough to", "  wrap onto a second line", "· two", "",
		"  if x {", "      y", "  }", "", noticeIcon}
	if got := insides(rows); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	screen, k := cellsOf(rows, 40), defaultTheme.other.marks
	if done, plain := screen.CellAt(1, 3), screen.CellAt(5, 3); done.Style.Attrs&uv.AttrBold == 0 || plain.Style.Attrs&uv.AttrBold != 0 {
		t.Errorf("only Done should be bold: %q", rows[3])
	}
	for name, at := range map[string]struct {
		x, y int
		ink  color.Color
	}{"inline code": {7, 3, k.green}, "a bullet": {1, 5, k.blue}, "a code block": {3, 10, k.green}} {
		if cell := screen.CellAt(at.x, at.y); !sameColor(cell.Style.Fg, at.ink) {
			t.Errorf("%s is %q in %v, want %v", name, cell.Content, cell.Style.Fg, at.ink)
		}
	}
}

func TestAnotherSessionsBandHasNoGapsInItsColours(t *testing.T) {
	text := marked + "\n\n\x1b[31;42mescaped\x1b[0m\ttab\r\nbell\x07"
	for _, queued := range []bool{false, true} {
		c := defaultTheme.other
		if queued {
			c = defaultTheme.otherQueued
		}
		it := theirs(text)
		it.Queued = queued
		var cache blockCache
		for _, width := range []int{6, 8, 12, 24, 40, 80, 200, 40} {
			rows := strings.Split(colored.draw(it, width, &cache, "planner"), "\n")
			for _, row := range rows {
				if ansi.StringWidth(row) != width {
					t.Fatalf("at %d, a row is %d wide: %q", width, ansi.StringWidth(row), ansi.Strip(row))
				}
			}
			checkTitledColours(t, "queued or not", rows, width, c)
			if joined := ansi.Strip(strings.Join(rows, "\n")); width >= 40 && (strings.Contains(joined, "**") || strings.Contains(joined, "`")) {
				t.Errorf("at %d, Markdown shows raw:\n%s", width, joined)
			}
		}
	}
}

func TestAQueuedMessagesColoursChangeWhenItsTurnStarts(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 60})
	var e events
	m.events(e.add("turn-started.v1", `{"messageIds":[]}`).list...)
	m.events(fromSession(2, "m1", marked))
	block := func() []string {
		top := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▅") })
		end := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▀") })
		return m.lines[top : end+1]
	}
	checkTitledColours(t, "queued", block(), 60, defaultTheme.otherQueued)
	e.position, e.list = 2, nil
	m.events(e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`).add("turn-started.v1", `{"messageIds":["m1"]}`).list...)
	checkTitledColours(t, "sent", block(), 60, defaultTheme.other)
}

func TestAShortMessagesSenderIsALabelInFrontOfIt(t *testing.T) {
	rows := strings.Split(colored.draw(theirs("**hi** `there`"), 50, nil, "planner"), "\n")
	if want := []string{noticeIcon + `  Session "planner"  hi there`}; !slices.Equal(insides(rows), want) {
		t.Fatalf("got %q, want %q", insides(rows), want)
	}
	checkBlockColours(t, "planner", rows, 50, len(`Session "planner"`), defaultTheme.other)
	for name, text := range map[string]string{"a code block": "```\nls\n```", "an indented code block": "    ls", "two lines": "a\nb"} {
		rows := insides(strings.Split(colored.draw(theirs(text), 50, nil, "planner"), "\n"))
		if rows[0] != `Session "planner"` || rows[1] != strings.Repeat("▄", 50) {
			t.Errorf("%s: got %q", name, rows)
		}
	}
}

func TestACopyOfAnotherSessionsMarkdownIsThatOfAReply(t *testing.T) {
	for _, width := range []int{12, 30, 80} {
		reply, copiedReply := copying(t, width)
		reply.Update(tea.WindowSizeMsg{Width: width, Height: 300})
		reply.events(appended(1, marked))
		dragCopy(t, reply, 0, 0, width-1, reply.ends[0]-1)
		m, copied := copying(t, width)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 300})
		m.events(fromSession(1, "m1", marked), fromSession(2, "m2", "next"))
		m.Update(titleMsg{"abc", "planner"})
		dragCopy(t, m, 0, 0, width-1, m.ends[0]-1)
		if !slices.Equal(*copied, *copiedReply) {
			t.Errorf("at %d, copied\n%q\na reply copies\n%q", width, *copied, *copiedReply)
		}
		*copied = nil
		dragCopy(t, m, 0, 0, width-1, m.ends[1]-1)
		if want := (*copiedReply)[0] + "\n\nnext"; len(*copied) != 1 || (*copied)[0] != want {
			t.Errorf("at %d, with the next message, copied %q, want %q", width, *copied, want)
		}
	}
}

func TestACopyFromTheTitleBarStartsAtTheMessage(t *testing.T) {
	for _, from := range []int{0, 1, 2, 3} {
		m, copied := copying(t, 30)
		e := fromSession(1, "m1", "")
		e.Data = jsontext.Value(`{"messageId":"m1","from":"session:abc","text":"**one**\ntwo"}`)
		m.events(e)
		dragCopy(t, m, 3, from, 29, 4)
		want := "one\ntwo"
		if from == 3 {
			want = "e\ntwo"
		}
		if !slices.Equal(*copied, []string{want}) {
			t.Errorf("from row %d, copied %q, want %q", from, *copied, want)
		}
	}
}

func TestTheBandsColoursAreReadable(t *testing.T) {
	th := defaultTheme
	for name, c := range map[string]struct {
		look  bandLook
		least float64
	}{
		"yours":       {th.you, 4.5},
		"queued":      {th.youQueued, 3},
		"not sent":    {th.unsent, 4.5},
		"theirs":      {th.other, 4.5},
		"queued, too": {th.otherQueued, 3},
	} {
		if c.look.title != nil {
			if brightness(c.look.title) >= brightness(c.look.fill) {
				t.Errorf("%s: the title bar isn't darker", name)
			}
			if got := contrast(c.look.text, c.look.title); got < c.least {
				t.Errorf("%s: the title's contrast is %.2f", name, got)
			}
			if got := contrast(c.look.icon, c.look.title); got <= contrast(c.look.icon, c.look.fill) {
				t.Errorf("%s: the icon is harder to read on the title's colour: %.2f", name, got)
			}
		}
		k := c.look.marks
		for ink, fg := range map[string]color.Color{"yellow": k.yellow, "cyan": k.cyan, "blue": k.blue, "green": k.green} {
			if got := contrast(fg, c.look.fill); got < c.least {
				t.Errorf("%s %s: contrast %.2f, want at least %v", name, ink, got, c.least)
			}
		}
		if got := contrast(k.dim, c.look.fill); got < 2.5 {
			t.Errorf("%s rules: contrast %.2f", name, got)
		}
	}
}

// checkNoControls holds a band to its width and to no escapes but those of its own colours.
func checkNoControls(t *testing.T, text, drawn string, width int) {
	t.Helper()
	for _, row := range strings.Split(drawn, "\n") {
		if ansi.StringWidth(row) != width || ansi.StringWidth(strings.ReplaceAll(row, "\t", "    ")) != width {
			t.Errorf("%q: a row is %d wide: %q", text, ansi.StringWidth(row), row)
		}
		for _, bad := range []string{"\x1b[41m", "\x1b]", "\a", "\t"} {
			if strings.Contains(row, bad) {
				t.Errorf("%q: a band holds %q: %q", text, bad, row)
			}
		}
	}
}

func TestEntitiesPutNoControlCharactersInABand(t *testing.T) {
	for _, text := range []string{"x &#27;[41mred y", "x &#27;]8;;http://evil&#7;click me", "a&#9;b"} {
		checkNoControls(t, text, colored.draw(theirs(text), 40, nil, "planner"), 40)
		checkNoControls(t, text, colored.render(mine(text), 40), 40)
	}
	// Inline HTML over two lines keeps them.
	rows := insides(strings.Split(colored.draw(theirs("a <span\nclass=x> b"), 40, nil, "planner"), "\n"))
	if want := []string{"a <span", "class=x> b"}; !slices.Equal(rows[titleRows:titleRows+2], want) {
		t.Errorf("got %q", rows)
	}
}

func TestAnUnterminatedEscapeLosesNoLines(t *testing.T) {
	m, copied := copying(t, 40)
	m.events(fromSession(1, "m1", "before\n\x1b]0;x\nlost line one\nlost line two"))
	dragCopy(t, m, 0, 0, 39, m.ends[0]-1)
	if want := []string{"before\n\nlost line one\nlost line two"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}

	m, copied = copying(t, 40)
	m.events(fromYou(1, "m1", "before\n\x1b]0;x\nlost line one\nlost line two"))
	if shown := ansi.Strip(strings.Join(m.lines, "\n")); !strings.Contains(shown, "lost line one") {
		t.Errorf("your message lost lines: %q", shown)
	}
	dragCopy(t, m, 0, 0, 39, m.ends[0]-1)
	if want := []string{"before\n\nlost line one\nlost line two"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}
