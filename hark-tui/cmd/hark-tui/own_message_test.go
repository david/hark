package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func fromYou(position int64, id, text string) client.Event {
	data, _ := json.Marshal(map[string]string{"messageId": id, "from": "user", "text": text})
	return client.Event{Event: api.Event{Position: position, Type: "message-received.v1", RecordedAt: sentAt, Data: data}}
}

// checkColours holds every cell of a band without a title bar to the colours of its place in it.
func checkColours(t *testing.T, name string, rows []string, width int, c bandLook) {
	t.Helper()
	screen := cellsOf(rows, width)
	k := c.marks
	inks := []color.Color{c.text, c.icon, c.problem, k.yellow, k.cyan, k.blue, k.green, k.dim}
	for y := range rows {
		for x := 0; x < width; x++ {
			cell := screen.CellAt(x, y)
			if cell.Width == 0 {
				continue
			}
			var mark string
			switch {
			case y == 0:
				mark = "▅"
			case y == len(rows)-1:
				mark = "▀"
			case x == 0 || x == width-1:
				mark = "█"
			}
			var ok bool
			if mark != "" {
				ok = cell.Content == mark && sameColor(cell.Style.Fg, c.fill) && cell.Style.Bg == nil
			} else {
				ok = sameColor(cell.Style.Bg, c.fill) && slices.ContainsFunc(inks, func(ink color.Color) bool { return ink != nil && sameColor(cell.Style.Fg, ink) })
			}
			if !ok {
				t.Fatalf("%s at %d: cell %d of row %d is %q in %v on %v: %q", name, width, x, y, cell.Content, cell.Style.Fg, cell.Style.Bg, rows[y])
			}
		}
	}
}

func TestYourMessagesMarkdownIsRendered(t *testing.T) {
	rows := strings.Split(colored.render(mine("**Fix** the `build`:\n- run vet\n- run tests\n- land it"), 40), "\n")
	want := []string{"Fix the build:", "· run vet", "· run tests", "· land it", "", bandIcon}
	if got := insides(rows); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	screen := cellsOf(rows, 40)
	if screen.CellAt(1, 1).Style.Attrs&uv.AttrBold == 0 || screen.CellAt(5, 1).Style.Attrs&uv.AttrBold != 0 {
		t.Errorf("only Fix should be bold: %q", rows[1])
	}
	if code, bullet := screen.CellAt(9, 1), screen.CellAt(1, 2); !sameColor(code.Style.Fg, defaultTheme.you.marks.green) || !sameColor(bullet.Style.Fg, defaultTheme.you.marks.blue) {
		t.Errorf("the code is in %v and the bullet in %v", code.Style.Fg, bullet.Style.Fg)
	}
	if got := insides(strings.Split(colored.render(mine("**go** `ahead`"), 30), "\n")); !slices.Equal(got, []string{bandIcon + "  go ahead"}) {
		t.Errorf("a short one isn't one row: %q", got)
	}
}

func TestYourBandsHaveNoGapsInTheirColours(t *testing.T) {
	th := defaultTheme
	for name, c := range map[string]bandLook{"sent": th.you, "queued": th.youQueued, "sending": th.youQueued, "not sent": th.unsent} {
		for _, text := range []string{marked, "```\ncode\n```", "| a | b |\n|-|-|\n| 1 | 2 |", "> quote\n\n---\n[l](u)", "1. `one`\n2. ~~two~~ *three*\n\x1b[41mred\x1b[0m\ttab"} {
			for _, width := range []int{6, 12, 40, 120} {
				var drawn string
				switch name {
				case "sending":
					drawn = pendingLine(colored, &pendingSend{text: text}, false, width)
				case "not sent":
					drawn = pendingLine(colored, &pendingSend{text: text, err: errors.New("**boom**")}, false, width)
				default:
					it := mine(text)
					it.Queued = name == "queued"
					drawn = colored.render(it, width)
				}
				rows := strings.Split(drawn, "\n")
				for _, row := range rows {
					if ansi.StringWidth(row) != width {
						t.Fatalf("%s at %d, a row is %d wide: %q", name, width, ansi.StringWidth(row), ansi.Strip(row))
					}
				}
				checkColours(t, name, rows, width, c)
				if name == "not sent" && width >= 12 && !strings.Contains(ansi.Strip(drawn), "**boom**") {
					t.Errorf("at %d, the error isn't literal: %q", width, ansi.Strip(drawn))
				}
			}
		}
	}
}

func TestEveryLineOfAMessageStartsARow(t *testing.T) {
	for text, want := range map[string][]string{
		"one\ntwo\nthree":               {"one", "two", "three"},
		"**a**\n`b`\n  c":               {"a", "b", "  c"},
		"total\n---\nend":               {"total", strings.Repeat("─", 58), "end"},
		"total\n===":                    {"total", "==="},
		"[image 1]: broken\n[x]: y":     {"[image 1]: broken", "[x]: y"},
		"see [image 1] and [image 2]":   {bandIcon + "  see [image 1] and [image 2]"},
		"at a:\n\tat b\n  at c":         {"at a:", "    at b", "  at c"},
		"  at a\n  at b":                {"  at a", "  at b"},
		"- one\n  two\n    three":       {"· one", "  two", "    three"},
		"=== RUN x\n    x.go:5\nFAIL x": {"=== RUN x", "    x.go:5", "FAIL x"},
	} {
		if got := insides(strings.Split(colored.render(mine(text), 60), "\n")); !slices.Equal(got[:len(got)-max(0, len(got)-len(want))], want) {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	// Replies are rendered as before.
	if got, want := replyRows("total\n---\n[x]: y\n\na\n  b", 60), []string{" total", "", " a", " b"}; !slices.Equal(got, want) {
		t.Errorf("a reply: got %q, want %q", got, want)
	}
}

func TestANoticeStaysLiteral(t *testing.T) {
	notice := notified(finished("completed"))
	if got := insides(strings.Split(colored.draw(notice, 80, nil, "fix *.go and `x`"), "\n")); !slices.Equal(got, []string{noticeIcon + "  Subagent \"fix *.go and `x`\" turn finished"}) {
		t.Errorf("got %q", got)
	}
}

func TestAMessageLooksTheSameWhileItIsSentAndOnceItArrives(t *testing.T) {
	// But for the footer's icon and time.
	words := func(rows []string) []string {
		if len(rows) == 3 {
			return []string{strings.TrimRight(strings.TrimSuffix(rowText(inside(rows[1])), "14:05"), " ")}
		}
		return rows[:len(rows)-2]
	}
	for _, text := range []string{"**go** `ahead`", "- a\n- b\n- c\n- d", "```\nls\n```", "# Title\n\ntext\n\nmore", marked} {
		for _, width := range []int{20, 40, 80} {
			for _, running := range []bool{false, true} {
				m := shortClockModel(t, &fakeAPI{id: "m1"}, width)
				m.Update(tea.WindowSizeMsg{Width: width, Height: 60})
				if running {
					m.events((&events{}).add("turn-started.v1", `{"messageIds":[]}`).list...)
				}
				send := m.enter(text)
				sending := m.newest(t)
				m.events(fromYou(2, "m1", text))
				m.Update(result(send))
				arrived := m.newest(t)
				if len(m.pending) != 0 || len(arrived) != len(sending) || !slices.Equal(words(arrived), words(sending)) {
					t.Errorf("%q at %d, running %v: sending %q, arrived %q", text, width, running, sending, arrived)
				}
			}
		}
	}
}

func TestACopyOfYourMessageIsWhatItShows(t *testing.T) {
	const list = "**Fix** the `build`:\n- run go vet\n- run go test"
	const shownList = "Fix the build:\n· run go vet\n· run go test"
	const long = "# Title\n\n**one** two three\n\nfour\n\n- five"
	const code = "run:\n```sh\ngo build ./...\ngo test\n```"
	const table = "| name | size |\n|---|---|\n| a | 1 |"
	const log = "at x:\n\tat y\n\tat z"
	for name, c := range map[string]struct {
		text           string
		x0, y0, x1, y1 int
		want           string
	}{
		"all of a list":            {list, 0, 0, 39, 5, shownList},
		"backwards":                {list, 39, 5, 0, 0, shownList},
		"a row with bold":          {list, 0, 1, 39, 1, "Fix the build:"},
		"a list item":              {list, 0, 2, 39, 2, "· run go vet"},
		"two list items":           {list, 0, 2, 39, 3, "· run go vet\n· run go test"},
		"a word":                   {list, 5, 1, 7, 1, "the"},
		"inline code's text":       {list, 9, 1, 13, 1, "build"},
		"from bold on":             {list, 1, 1, 7, 1, "Fix the"},
		"from a word to the end":   {list, 10, 2, 39, 3, "vet\n· run go test"},
		"a first word in bold":     {list, 1, 1, 3, 1, "Fix"},
		"inside a bold run":        {"is **very important**", 4, 1, 39, 1, "very important"},
		"up to a bold word":        {"it is **important**", 4, 1, 39, 1, "is important"},
		"a link's line":            {"see [docs](u)\nnow", 0, 1, 39, 1, "see docs (u)"},
		"all of a long one":        {long, 0, 0, 39, 9, "Title\n\none two three\n\nfour\n\n· five"},
		"a long one's first row":   {long, 0, 1, 39, 1, "Title"},
		"from its third row":       {long, 1, 3, 39, 3, "one two three"},
		"to inside its third row":  {long, 0, 0, 7, 3, "Title\n\none two"},
		"all of code":              {code, 0, 0, 39, 5, "run:\ngo build ./...\ngo test"},
		"a code line":              {code, 0, 2, 39, 2, "go build ./..."},
		"the code's lines":         {code, 0, 2, 39, 3, "go build ./...\ngo test"},
		"a table":                  {table, 0, 0, 39, 8, "┌──────┬──────┐\n│ name │ size │\n├──────┼──────┤\n│ a    │ 1    │\n└──────┴──────┘"},
		"an indented line":         {log, 0, 2, 39, 2, "    at y"},
		"from an indented word":    {log, 5, 2, 39, 2, "at y"},
		"a repeated word":          {"go go go", 7, 1, 8, 1, "go"},
		"all of one row":           {"**go** `ahead`", 0, 1, 39, 1, "go ahead"},
		"one row's second word":    {"**go** `ahead`", 7, 1, 39, 1, "ahead"},
		"a row of one rule":        {"---", 0, 0, 39, 4, strings.Repeat("─", 38)},
		"a blank row":              {"a\n\nb", 0, 2, 39, 2, ""},
		"an entity":                {"a &amp; b", 0, 1, 39, 1, "a & b"},
		"an image tag, as written": {"[image 1]: broken", 0, 1, 39, 1, "[image 1]: broken"},
	} {
		m, copied := copying(t, 40)
		m.events(fromYou(1, "m1", c.text))
		dragCopy(t, m, c.x0, c.y0, c.x1, c.y1)
		if !slices.Equal(*copied, copies(c.want)) {
			t.Errorf("%s: copied %q, want %q of %q", name, *copied, c.want, ansi.Strip(strings.Join(m.lines, "\n")))
		}
	}
}

func TestACopyOfAMessageBeingSentIsWhatItShows(t *testing.T) {
	m, copied := copying(t, 40)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 30})
	m.enter("**one**\ntwo\nthree\nfour")
	dragCopy(t, m, 0, 0, 39, m.ends[0]-1)
	if want := []string{"one\ntwo\nthree\nfour"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestAForksOriginalConversationAndWhereItBeganWorkWithTheBands(t *testing.T) {
	m, copied := copying(t, 50)
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 40})
	theirs := fromSession(3, "m2", "**their** note\nover two lines")
	mine := fromYou(2, "m1", "**my** note")
	var e events
	e.add("session-created.v1", `{"cwd":"/w","forkedFrom":"none"}`)
	m.events(e.list...)
	m.events(mine, theirs)
	e.position, e.list = 3, nil
	e.add("turn-started.v1", `{"messageIds":["m1","m2"]}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[]}`).
		add("session-created.v1", `{"cwd":"/w","forkedFrom":{"sessionId":"abc","position":5}}`)
	m.events(e.list...)
	m.events(fromYou(7, "m3", "after `the` fork"))
	m.Update(titleMsg{"abc", "the *original*"})

	view := ansi.Strip(strings.Join(m.lines, "\n"))
	last := -1
	for _, want := range []string{"█" + bandIcon + "  my note", `█Session "the *original*"`, "▄▄▄", "█their note", "█over two lines", ` ·  forked here from session "the *original*"`, "█" + bandIcon + "  after the fork"} {
		if at := strings.Index(view, want); at < last || strings.Count(view, want) < 1 {
			t.Fatalf("%q isn't shown in order:\n%s", want, view)
		} else {
			last = at
		}
	}
	forked := slices.IndexFunc(m.lines, func(l string) bool { return strings.Contains(ansi.Strip(l), "forked here") })
	if strings.Contains(m.lines[forked], "48;2;") {
		t.Errorf("the line where the fork began is in a band's colours: %q", m.lines[forked])
	}

	dragCopy(t, m, 0, 0, 49, len(m.lines)-1)
	all := "my note\n\ntheir note\nover two lines\n\n"
	if len(*copied) != 1 || !strings.HasPrefix((*copied)[0], all) || !strings.Contains((*copied)[0], "forked here from session \"the *original*\"\n\nafter the fork") {
		t.Errorf("copied %q", *copied)
	}
	*copied = nil
	dragCopy(t, m, 0, forked, 49, forked)
	if want := []string{`forked here from session "the *original*"`}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestASelectedListItemCopiesThatItemNotALaterMatch(t *testing.T) {
	const text = "- build\n- test\n- push\n\nIf build fails, skip test and push nothing."
	for _, c := range []struct {
		from, to int
		want     string
	}{{1, 1, "· build"}, {2, 2, "· test"}, {1, 2, "· build\n· test"}} {
		m, copied := copying(t, 60)
		m.events(fromYou(1, "m1", text))
		dragCopy(t, m, 0, c.from, 59, c.to)
		if !slices.Equal(*copied, []string{c.want}) {
			t.Errorf("rows %d to %d: copied %q, want %q", c.from, c.to, *copied, c.want)
		}
	}
}

// newestBand is the last band on screen, with its colours.
func (m *model) newestBand(t *testing.T) []string {
	t.Helper()
	bottom := -1
	for i := len(m.lines) - 1; i >= 0; i-- {
		switch row := ansi.Strip(m.lines[i]); {
		case strings.HasPrefix(row, "▀") && bottom < 0:
			bottom = i
		case strings.HasPrefix(row, "▅") && bottom >= 0:
			return m.lines[i : bottom+1]
		}
	}
	t.Fatalf("no band:\n%s", strings.Join(m.lines, "\n"))
	return nil
}

func TestTheFirstMessageOfANewSessionKeepsItsBandWhenItArrives(t *testing.T) {
	for text, shown := range map[string]string{"**go** `ahead`": "go ahead", "**Fix** the `build`:\n- run vet\n- run tests\n- land it": "Fix the build:\n· run vet\n· run tests\n· land it"} {
		m := newSessionModel(t, &fakeAPI{newID: "s1", id: "m1", titles: map[string]string{"s1": ""}})
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		create := m.enter(text)
		sending := m.newestBand(t)
		checkColours(t, "creating", sending, 80, defaultTheme.youQueued)
		dragCopy(t, m, 0, 0, 79, m.ends[0]-1)
		if !slices.Equal(copied, []string{shown}) {
			t.Errorf("while the session is created, copied %q", copied)
		}
		m.Update(result(create))
		checkColours(t, "sending", m.newestBand(t), 80, defaultTheme.youQueued)
		m.events(fromYou(1, "m1", text))
		m.Update(sentMsg{send: m.queue[0], messageID: "m1"})
		arrived := m.newestBand(t)
		checkColours(t, "arrived", arrived, 80, defaultTheme.you)
		words := func(band []string) []string {
			var rows []string
			for _, row := range band[1 : len(band)-1] {
				rows = append(rows, inside(ansi.Strip(row)))
			}
			if len(rows) == 1 {
				stamp := strings.TrimSpace(stamped)
				return []string{strings.TrimRight(strings.TrimSuffix(rowText(rows[0]), stamp), " ")}
			}
			return rows[:len(rows)-1]
		}
		if len(m.pending) != 0 || len(arrived) != len(sending) || !slices.Equal(words(arrived), words(sending)) {
			t.Errorf("sending %q, arrived %q", words(sending), words(arrived))
		}
	}
}

func numbered(name string, n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("%s %d.", name, i+1)
	}
	return strings.Join(lines, "\n")
}

// answered is a window with 20 rows of conversation, showing a message and its reply of 40 lines.
func answered(t *testing.T, message string) (*model, *[]string) {
	t.Helper()
	m, copied := copying(t, 40)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	if m.view.Height() != 20 {
		t.Fatalf("set up: %d rows of conversation", m.view.Height())
	}
	m.events(fromYou(1, "m1", message), appendedTo(2, "a1", numbered("reply", 40)))
	return m, copied
}

func appendedTo(position int64, id, text string) client.Event {
	e := (&events{}).add("assistant-text-appended.v1", fmt.Sprintf(`{"messageId":%q,"text":%q}`, id, text)).list[0]
	e.Position = position
	return e
}

func (m *model) scrollTo(offset int) {
	m.view.SetYOffset(offset)
	m.atEnd = false
	m.stale = true
}

func TestYourMessageScrollsOffWithTheReply(t *testing.T) {
	m, _ := answered(t, "the question")
	screen := ansi.Strip(m.View().Content)
	if first, _, _ := strings.Cut(screen, "\n"); !strings.Contains(first, "reply ") || strings.Contains(screen, "the question") {
		t.Errorf("at the end:\n%s", screen)
	}
	m.scrollTo(m.ends[0] + 10)
	if first, _, _ := strings.Cut(ansi.Strip(m.View().Content), "\n"); !strings.Contains(first, "reply ") {
		t.Errorf("scrolled back, the top row is %q", first)
	}
}
