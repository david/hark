package main

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
	"hark/client/conversation"
)

// selecting is a model of the given size whose clock stands still, and what it copied.
func selecting(t *testing.T, width int, now *time.Time) (*model, *[]string) {
	t.Helper()
	m, copied := copying(t, width)
	m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
	if now == nil {
		now = new(time.Time)
		*now = time.Unix(1000, 0)
	}
	m.now = func() time.Time { return *now }
	return m, copied
}

func press(m *model, x, y int) tea.Cmd {
	_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, released := m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return tea.Batch(cmd, released)
}

func multiClick(t *testing.T, m *model, x, y, n int) {
	t.Helper()
	for range n {
		press(m, x, y)
	}
	_, cmd := m.Update(copyDue(m.copyTicks))
	perform(t, m, cmd)
}

// find is where a text is on the screen.
func find(t *testing.T, m *model, text string) (x, y int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(m.view.View()), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	t.Fatalf("no %q in\n%s", text, ansi.Strip(m.view.View()))
	return 0, 0
}

var reversed = regexp.MustCompile("(?s)\x1b\\[7m(.*?)\x1b\\[")

func highlighted(m *model) []string {
	var out []string
	for _, line := range strings.Split(m.content, "\n") {
		if found := reversed.FindStringSubmatch(line); found != nil {
			out = append(out, found[1])
		}
	}
	return out
}

func fromUser(position int64, id, text string) client.Event {
	e := fromSession(position, id, text)
	e.Data = jsontext.Value(strings.Replace(string(e.Data), "session:abc", "user", 1))
	return e
}

func dragAll(t *testing.T, m *model) {
	t.Helper()
	last := len(m.parts) - 1
	if _, ok := m.parts[last].(working); ok {
		last--
	}
	drag(t, m, 0, 0, m.width-1, m.ends[last]-1)
}

func TestDraggingOverWrappedTextCopiesItAsOneLine(t *testing.T) {
	const long = "alpha beta gamma delta epsilon zeta eta theta iota kappa"
	for name, c := range map[string]struct{ text, want string }{
		"a paragraph":           {long, long},
		"two spaces at a break": {"alpha beta gamma delta  epsilon", "alpha beta gamma delta  epsilon"},
		"styled text":           {"alpha **beta gamma delta epsilon** `zeta eta` theta iota", "alpha beta gamma delta epsilon zeta eta theta iota"},
		"paragraphs":            {long + "\n\n" + long, long + "\n\n" + long},
		"a line break":          {long + "\nnew line", long + "\nnew line"},
		"list items":            {"- " + long + "\n- two\n  - " + long, "· " + long + "\n· two\n  ◦ " + long},
		"a quote":               {"> " + long + "\n>\n> two", "│ " + long + "\n│\n│ two"},
		"code":                  {"```\nif x {\n    " + long + "\n\n}\n```", "if x {\n    " + long + "\n\n}"},
		"code in an item":       {"- one\n\n  ```\n  " + long + "\n  ```", "· one\n\n    " + long},
		"a URL":                 {"See https://example.com/a/very/long/path/to/some-page.html?q=1 now", "See https://example.com/a/very/long/path/to/some-page.html?q=1 now"},
		"a path in code":        {"```\ncat /home/you/projects/example/cmd/tool/main.go\n```", "cat /home/you/projects/example/cmd/tool/main.go"},
		"wide text":             {strings.Repeat("移動する", 10), strings.Repeat("移動する", 10)},
	} {
		m, copied := selecting(t, 26, nil)
		m.events(appended(1, c.text))
		dragAll(t, m)
		if want := []string{c.want}; !slices.Equal(*copied, want) {
			t.Errorf("%s: copied %q, want %q", name, *copied, want)
		}
	}
}

func TestDraggingOverAWrappedMessageUndoesTheWrapping(t *testing.T) {
	for _, c := range []struct {
		e      client.Event
		widths []int
		want   string
	}{
		{fromUser(1, "m1", "alpha **beta** gamma delta epsilon zeta\n- one"), []int{26, 31, 80}, "alpha beta gamma delta epsilon zeta\n· one"},
		{fromSession(1, "m1", "alpha beta gamma delta epsilon zeta\n\n- one two three four five six seven"), []int{12, 26, 31, 80}, "alpha beta gamma delta epsilon zeta\n\n· one two three four five six seven"},
	} {
		for _, width := range c.widths {
			m, copied := selecting(t, width, nil)
			m.events(c.e)
			dragAll(t, m)
			if want := []string{c.want}; !slices.Equal(*copied, want) {
				t.Errorf("at %d, copied %q, want %q", width, *copied, want)
			}
		}
	}
}

func TestADragThatStartsOrEndsAtAWrapAddsNoSpace(t *testing.T) {
	m, copied := selecting(t, 26, nil)
	m.events(appended(1, "alpha beta gamma delta epsilon zeta"))
	drag(t, m, 25, 0, 7, 1)
	drag(t, m, 18, 0, 0, 1)
	drag(t, m, 18, 0, 1, 1)
	if want := []string{"epsilon", "delta", "delta e"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestTheEmptyRowsAtADragsEndsArentCopied(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "One.\n\nTwo.\n\n```\n    code\n```\n\nThree."))
	drag(t, m, 0, 1, 39, 3)
	drag(t, m, 0, 0, 39, 3)
	drag(t, m, 39, 5, 0, 3)
	if want := []string{"Two.", "One.\n\nTwo.", "    code"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestTheWorkingRowIsNeverSelected(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events((&events{}).add("turn-started.v1", `{"messageIds":[]}`).add("assistant-text-appended.v1", `{"messageId":"a1","text":"some words"}`).list...)
	x, y := find(t, m, workingText)
	for n := range 4 {
		multiClick(t, m, x, y, n+1)
		if got := highlighted(m); len(got) != 0 {
			t.Errorf("%d clicks highlighted %q", n+1, got)
		}
		m.clicks = clicks{}
	}
	if len(*copied) != 0 {
		t.Errorf("clicks copied %q", *copied)
	}
	drag(t, m, 1, 0, x+3, y)
	if want := []string{"some words"}; !slices.Equal(*copied, want) || !slices.Equal(highlighted(m), want) {
		t.Errorf("a drag copied %q and highlighted %q, want %q", *copied, highlighted(m), want)
	}
}

func TestADoubleClickCopiesAWord(t *testing.T) {
	for _, c := range []struct{ text, at, want string }{
		{"plain words here", "words", "words"},
		{"see foo_bar.go, then", "bar", "foo_bar.go"},
		{"it is in `cmd/hark-tui/main.go`.", "tui", "cmd/hark-tui/main.go"},
		{"say \"hello\" twice", "hello", "hello"},
		{"the 'quoted' one", "quoted", "quoted"},
		{"I don't know.", "don", "don't"},
		{"the end.", "end", "end"},
		{"(https://example.com/a_(b)?x=1,2#top).", "example", "https://example.com/a_(b)?x=1,2#top"},
		{"a [label](https://example.com/x) here", "example", "https://example.com/x"},
		{"at main.go:12: boom", "main", "main.go:12"},
		{"edit ~/.config/hark/tui.toml;", "hark", "~/.config/hark/tui.toml"},
		{"pass --dry-run=yes now", "dry", "--dry-run=yes"},
		{"call fmt.Println(name) now", "Println", "fmt.Println"},
		{"call fmt.Println(name) now", "name", "name"},
		{"open https://example.com/a/very/long/path/to/some/page.html now", "some", "https://example.com/a/very/long/path/to/some/page.html"},
		{"a well-known-and-much-hyphenated-word here", "much", "well-known-and-much-hyphenated-word"},
		{"das Straßenfest, morgen", "fest", "Straßenfest"},
		{"see 移動する。次", "動", "移動する"},
	} {
		m, copied := selecting(t, 32, nil)
		m.events(appended(1, c.text))
		x, y := find(t, m, c.at)
		multiClick(t, m, x, y, 2)
		if want := []string{c.want}; !slices.Equal(*copied, want) {
			t.Errorf("%q in %q: copied %q, want %q", c.at, c.text, *copied, want)
		}
		if got := strings.Join(highlighted(m), ""); got != c.want {
			t.Errorf("%q in %q: highlighted %q, want %q", c.at, c.text, got, c.want)
		}
	}
	m, copied := selecting(t, 32, nil)
	m.events(appended(1, "one two"))
	for _, x := range []int{0, 4, 20} {
		multiClick(t, m, x, 0, 2)
	}
	if len(*copied) != 0 || m.sel.shown {
		t.Errorf("a double-click on no word copied %q", *copied)
	}
}

func TestATripleClickCopiesASentenceOrALineOfCode(t *testing.T) {
	const prose = "First one here. Does the second, e.g. this one, wrap over rows? See foo.go and v1.2 (it's new!) or etc. and so on… right. Last"
	for _, c := range []struct{ text, at, want string }{
		{prose, "First", "First one here."},
		{prose, "wrap", "Does the second, e.g. this one, wrap over rows?"},
		{prose, "new", "See foo.go and v1.2 (it's new!) or etc. and so on… right."},
		{prose, "Last", "Last"},
		{`He said \"stop.\" Then left.`, "stop", `He said "stop."`},
		{`do this. then that.`, "then", "then that."},
		{"A sentence with\na line break. Next.", "line", "A sentence with\na line break."},
		{"- One item. It has two.\n- Other", "item", "One item."},
		{"Heading:\n\n- Other", "Head", "Heading:"},
		{"```\nfirst. line\n    a much longer line. It wraps over rows\nlast\n```", "much", "    a much longer line. It wraps over rows"},
	} {
		m, copied := selecting(t, 32, nil)
		m.events(appended(1, c.text))
		x, y := find(t, m, c.at)
		multiClick(t, m, x, y, 3)
		if want := []string{c.want}; !slices.Equal(*copied, want) {
			t.Errorf("%q in %q: copied %q, want %q", c.at, c.text, *copied, want)
		}
	}
	m, copied := selecting(t, 20, nil)
	m.events(fromSession(1, "m1", "First of all. The second one wraps. Third."))
	x, y := find(t, m, "First")
	multiClick(t, m, x, y, 3)
	x, y = find(t, m, "wraps")
	multiClick(t, m, x, y, 3)
	if want := []string{"First of all.", "The second one wraps."}; !slices.Equal(*copied, want) {
		t.Errorf("in a message: copied %q, want %q", *copied, want)
	}
}

func TestAQuadrupleClickCopiesAParagraphAListItemOrACodeBlock(t *testing.T) {
	const reply = "One. Two is a longer sentence here.\nThree.\n\nOther.\n\n- item one. It is long enough to wrap\n  - nested\n- item two\n\n> quoted text. It is long enough to wrap\n\n```\nif x {\n    y. z\n\n}\n```\n\nEnd."
	message := "Intro. More\nof it.\n- item one. It is long enough to wrap\n- item two\n\n```\nif x {\n\n    y. z\n}\n```\nEnd."
	code := "if x {\n    y. z\n\n}"
	for _, c := range []struct{ at, want string }{
		{"Three", "One. Two is a longer sentence here.\nThree."}, {"Other", "Other."},
		{"item one", "item one. It is long enough to wrap"}, {"nested", "nested"}, {"item two", "item two"},
		{"quoted", "quoted text. It is long enough to wrap"},
		{"if x", code}, {"y. z", code}, {"End", "End."},
	} {
		m, copied := selecting(t, 32, nil)
		m.events(appended(1, reply))
		x, y := find(t, m, c.at)
		multiClick(t, m, x, y, 4)
		if want := []string{c.want}; !slices.Equal(*copied, want) {
			t.Errorf("%q in a reply: copied %q, want %q", c.at, *copied, want)
		}
	}
	for _, c := range []struct{ at, want string }{
		{"Intro", "Intro. More\nof it."}, {"enough", "item one. It is long enough to wrap"}, {"item two", "item two"},
		{"y. z", "if x {\n\n    y. z\n}"}, {"End", "End."},
	} {
		m, copied := selecting(t, 32, nil)
		m.events(fromSession(1, "m1", message))
		x, y := find(t, m, c.at)
		multiClick(t, m, x, y, 4)
		if want := []string{c.want}; !slices.Equal(*copied, want) {
			t.Errorf("%q in a message: copied %q, want %q", c.at, *copied, want)
		}
	}
}

func TestClicksInATableStayInTheirCell(t *testing.T) {
	const table = "| file | what it does |\n|---|---:|\n| cmd/tool/selection_and_more_words.go | Selects some text. Copies it to the clipboard |\n| b.go | short |"
	for _, prefix := range []string{"", "> "} {
		for _, c := range []struct {
			at   string
			n    int
			want string
		}{
			{"cmd/", 2, "cmd/tool/selection_and_more_words.go"},
			{"b.go", 2, "b.go"},
			{"Copies", 3, "Copies it to the clipboard"},
			{"Copies", 4, "Selects some text. Copies it to the clipboard"},
			{"file", 4, "file"},
		} {
			m, copied := selecting(t, 42, nil)
			m.events(appended(1, prefix+strings.ReplaceAll(table, "\n", "\n"+prefix)))
			x, y := find(t, m, c.at)
			multiClick(t, m, x, y, c.n)
			if want := []string{c.want}; !slices.Equal(*copied, want) {
				t.Errorf("%d clicks on %q after %q: copied %q, want %q", c.n, c.at, prefix, *copied, want)
			}
			if got := strings.Join(highlighted(m), ""); strings.ContainsAny(got, "│┌") || tidy(got) == "" {
				t.Errorf("%d clicks on %q: highlighted %q", c.n, c.at, got)
			}
		}
	}
}

func TestClicksCountOnlyWhenQuickAndInOnePlace(t *testing.T) {
	now := time.Unix(1000, 0)
	m, copied := selecting(t, 40, &now)
	m.events(appended(1, "One two. Three four.\n\nOther"))
	press(m, 5, 0)
	press(m, 5, 0)
	if got := highlighted(m); !slices.Equal(got, []string{"two"}) {
		t.Fatalf("a double-click highlighted %q", got)
	}
	now = now.Add(clickEvery)
	perform(t, m, press(m, 5, 0))
	if m.sel.shown || len(highlighted(m)) != 0 {
		t.Error("a slow third click didn't clear the selection")
	}
	if want := []string{"two"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
	for _, at := range []point{{0, 10}, {2, 2}, {0, 2}} {
		perform(t, m, press(m, at.col, at.line))
		if m.sel.shown {
			t.Errorf("a click elsewhere, at %v, selected something", at)
		}
	}
	if len(*copied) != 1 {
		t.Errorf("single clicks copied: %q", *copied)
	}
}

func TestAMultiClickHighlightsEachStepAndCopiesOnce(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "One two. Three four."))
	var due []tea.Cmd
	for i, want := range []string{"", "two", "One two.", "One two. Three four.", "One two. Three four."} {
		due = append(due, press(m, 5, 0))
		if got := strings.Join(highlighted(m), ""); got != want {
			t.Errorf("click %d highlighted %q, want %q", i+1, got, want)
		}
		if len(*copied) != 0 {
			t.Fatalf("click %d copied %q at once", i+1, *copied)
		}
	}
	for _, cmd := range due {
		perform(t, m, cmd)
	}
	if want := []string{"One two. Three four."}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestAKeyRightAfterAMultiClickStillCopies(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "One two."))
	press(m, 5, 0)
	due := press(m, 5, 0)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	perform(t, m, cmd)
	perform(t, m, due)
	if want := []string{"two"}; !slices.Equal(*copied, want) || m.sel.shown {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestClickingTheTopRowOfAScrolledViewDoesntScrollIt(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m.events(appended(1, strings.Repeat("word\n\n", 30)))
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	for !strings.Contains(ansi.Strip(m.lines[m.view.YOffset()]), "word") {
		m.view.ScrollUp(1)
	}
	offset := m.view.YOffset()
	multiClick(t, m, 2, 0, 2)
	if want := []string{"word"}; m.view.YOffset() != offset || !slices.Equal(*copied, want) {
		t.Errorf("offset %d, want %d; copied %q, want %q", m.view.YOffset(), offset, *copied, want)
	}
}

func TestOnlyWhatIsCopiedIsHighlighted(t *testing.T) {
	m, copied := selecting(t, 30, nil)
	e := received(1, "m1", "your words")
	e.RecordedAt = "2026-12-22T14:05:00Z"
	m.events(e, fromSession(2, "m2", "its words, long enough to wrap over rows"), appended(3, "- a reply long enough that it wraps\n\n```\ncode\n```"))
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 40})
	dragAll(t, m)
	want := []string{"your words", "its words, long enough to", "wrap over rows", "· a reply long enough that", "it wraps", "code"}
	if got := highlighted(m); !slices.Equal(got, want) {
		t.Errorf("highlighted %q, want %q\ncopied %q", got, want, *copied)
	}
}

func TestClicksInYourMessageCopyWhatItShows(t *testing.T) {
	const cut = "One two three four five six seven. Eight nine ten eleven twelve thirteen fourteen. Fifteen\nsixteen.\n\nOther paragraph."
	const code = "```\nif x {\n    a()\n    b()\n\tc()\n}\n```\nafter"
	for _, c := range []struct {
		text, at string
		n        int
		want     []string
	}{
		{"**Fix** `foo_bar.go`", "bar", 2, []string{"foo_bar.go"}},
		{"**Fix** it. Then\n- land", "Fix", 3, []string{"Fix it."}},
		{"do:\n- run *vet*", "vet", 4, []string{"run vet"}},
		{cut, "seven", 3, []string{"One two three four", "five six seven."}},
		{cut, "ten", 3, []string{"Eight", "nine ten eleven twelv"}},
		{cut, "ten", 4, []string{"One two three four", "five six seven. Eight", "nine ten eleven twelv"}},
		{code, "if x", 4, []string{"if x {", "    a()", "    b()"}},
	} {
		m, copied := selecting(t, 24, nil)
		m.events(fromUser(1, "m1", c.text))
		x, y := find(t, m, c.at)
		multiClick(t, m, x, y, c.n)
		joint := " "
		if c.text == code {
			joint = "\n"
		}
		if want := []string{strings.Join(c.want, joint)}; !slices.Equal(*copied, want) {
			t.Errorf("%d clicks on %q in %q: copied %q, want %q", c.n, c.at, c.text, *copied, want)
		}
		if got := highlighted(m); !slices.Equal(got, c.want) {
			t.Errorf("%d clicks on %q in %q: highlighted %q, want %q", c.n, c.at, c.text, got, c.want)
		}
	}
}

func TestAQuadrupleClickOnBlankCodeSelectsNothing(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "```\n   \n\t\n```"))
	multiClick(t, m, 4, 0, 4)
	if len(*copied) != 0 || m.sel.shown {
		t.Errorf("copied %q", *copied)
	}
}

func TestEveryEntrysLinesCanBeClicked(t *testing.T) {
	failed := &conversation.Item{Kind: conversation.TurnEnd, Reason: "error", Errors: []string{"claude exited. It said nothing more than this"}}
	rows := inUTC().rows(failed, 24, nil, "")
	m := &model{parts: []any{failed}, partRows: [][]row{rows}, starts: []int{0}, ends: []int{len(rows)}, lines: texts(rows)}
	last := len(rows) - 1
	for _, n := range []int{3, 4} {
		m.sel = selection{shown: true, pieces: m.clicked(point{last, 6}, n)}
		if got := m.selectedText(); got != failed.Errors[0] {
			t.Errorf("%d clicks: got %q", n, got)
		}
	}
}

var brokenCodes = []string{
	"log \x1b\nnext line of it", "\x1b[31\nmore", "\x1b]0;title\nmore text", "\x1b]0;a title\tand\x1b[3\t1m a tab\nmore",
	"\x1b]0;an unclosed title\nand a line that is long enough to wrap over rows \x1b]8;;https://example.com\nend \x1b",
	"\x1b[31mred\x1b[m and a line that is long enough \x1b[31to wrap over \x1bProws\n\x1b\\end\t\x1b[",
}

func TestAnUnfinishedEscapeCodeCrashesNothing(t *testing.T) {
	for _, text := range brokenCodes {
		table := "| a | b |\n|---|---|\n| " + strings.ReplaceAll(text, "\n", " ") + " | " + strings.ReplaceAll(text, "\n", " ") + " |"
		for _, width := range []int{1, 9, 24, 80} {
			for name, send := range map[string]func(m *model){
				"yours":         func(m *model) { m.events(fromUser(1, "m1", text)) },
				"yours, cut":    func(m *model) { m.events(fromUser(1, "m1", text+"\n"+text+"\n"+text)) },
				"a session's":   func(m *model) { m.events(fromSession(1, "m1", text)) },
				"a titled one":  func(m *model) { m.Update(titleMsg{"abc", text}); m.events(fromSession(1, "m1", text)) },
				"a failed turn": func(m *model) { m.events(fromChild(1, "m1", finished("error", "boom "+text))) },
				"a reply":       func(m *model) { m.events(appended(1, text)) },
				"a code block":  func(m *model) { m.events(appended(1, "```\n"+text+"\n```\n\n- "+text+"\n\n> "+text)) },
				"a table":       func(m *model) { m.events(appended(1, table)) },
				"being sent":    func(m *model) { m.pending = append(m.pending, &pendingSend{text: text}); m.Update(nil) },
				"not sent": func(m *model) {
					m.pending = append(m.pending, &pendingSend{text: text, err: errors.New(text)})
					m.Update(nil)
				},
				"a call and a turn's error": func(m *model) {
					description, _ := json.Marshal(text)
					e := &events{}
					m.events(e.add("turn-started.v1", `{"messageIds":[]}`).
						add("tool-call-requested.v1", `{"toolCallId":"c1","command":"x","description":`+string(description)+`}`).
						add("turn-ended.v1", `{"reason":"error","errors":[`+string(description)+`]}`).list...)
				},
			} {
				m, _ := selecting(t, width, nil)
				send(m)
				m.View()
				if len(m.parts) == 0 {
					t.Fatalf("%s: nothing is drawn", name)
				}
				drag(t, m, 0, 0, width-1, min(len(m.lines), m.view.Height())-1)
				for y := range min(len(m.lines), m.view.Height()) {
					for _, n := range []int{2, 3, 4} {
						multiClick(t, m, min(6, width-1), y, n)
					}
				}
				m.View()
			}
			for _, kind := range []conversation.Kind{conversation.Notice, conversation.ContextChanged} {
				colored.rows(&conversation.Item{Kind: kind, Text: text}, width, nil, "")
			}
		}
	}
}

func TestAMessagesColourCodesArentCopied(t *testing.T) {
	const text = "one \x1b[31mred words\x1b[m here\ntwo"
	for name, e := range map[string]client.Event{"yours": fromUser(1, "m1", text), "a session's": fromSession(1, "m1", text)} {
		m, copied := selecting(t, 40, nil)
		m.events(e)
		dragAll(t, m)
		x, y := find(t, m, "words")
		multiClick(t, m, x, y, 2)
		if want := []string{"one red words here\ntwo", "words"}; !slices.Equal(*copied, want) {
			t.Errorf("%s: copied %q, want %q", name, *copied, want)
		}
	}
}

func TestADoubleClickSoonAfterAnotherSelectsItsWord(t *testing.T) {
	now := time.Unix(1000, 0)
	m, copied := selecting(t, 40, &now)
	m.events(appended(1, "one two three"))
	press(m, 2, 0)
	press(m, 2, 0)
	first := copyDue(m.copyTicks)
	now = now.Add(300 * time.Millisecond)
	perform(t, m, press(m, 6, 0))
	now = now.Add(100 * time.Millisecond)
	_, cmd := m.Update(first)
	perform(t, m, cmd)
	now = now.Add(50 * time.Millisecond)
	press(m, 6, 0)
	if got := highlighted(m); !slices.Equal(got, []string{"two"}) {
		t.Errorf("highlighted %q, want the second word", got)
	}
	_, cmd = m.Update(copyDue(m.copyTicks))
	perform(t, m, cmd)
	if want := []string{"one", "two"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestAOneRowMessageCopiesAndHighlightsOnlyItsText(t *testing.T) {
	for name, c := range map[string]struct {
		e    client.Event
		want string
	}{"yours": {fromUser(1, "m1", "short text. More"), "short text. More"}, "a session's": {fromSession(1, "m1", "its text"), "its text"}} {
		m, copied := selecting(t, 80, nil)
		m.events(c.e)
		if m.ends[0] != oneRowBand {
			t.Fatalf("%s: not one row: %q", name, m.lines)
		}
		dragAll(t, m)
		x, y := find(t, m, "text")
		if got := highlighted(m); !slices.Equal(got, []string{c.want}) {
			t.Errorf("%s: highlighted %q, want %q", name, got, c.want)
		}
		multiClick(t, m, x, y, 2)
		if got := highlighted(m); !slices.Equal(got, []string{"text"}) {
			t.Errorf("%s: a double-click highlighted %q", name, got)
		}
		if want := []string{c.want, "text"}; !slices.Equal(*copied, want) {
			t.Errorf("%s: copied %q, want %q", name, *copied, want)
		}
	}
}

// Whatever the text and the width, a copy of everything is the text, and the highlight shows the copy but for the
// spaces and breaks between rows.
func TestACopyIsTheTextAtAnyWidth(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	words := []string{"a", "of", "word", "longer-word", "https://example.com/a/b-c/d", "e.g.", "移動する", "🚀", "x-", "-", "--flag", "naïve", "no\u00a0break", "(so)", "supercalifragilistic", "  two", "\ttab", "\n", "\n\n", "\r\n"}
	for range 3000 {
		var b strings.Builder
		b.WriteString("start")
		for range random.IntN(25) {
			b.WriteString([]string{" ", " ", " ", ""}[random.IntN(4)] + words[random.IntN(len(words))])
		}
		text := strings.TrimSpace(b.String())
		width := 4 + random.IntN(40)
		rows := band(bandText{rows: literalRows(text, width, lineRow), tall: true}, bandIcon, "", nil, width, defaultTheme.you, 0)
		m := &model{parts: []any{nil}, partRows: [][]row{rows}, starts: []int{0}, ends: []int{len(rows)}, lines: texts(rows)}
		m.sel = selection{shown: true, head: point{len(rows), 0}}
		if got, want := m.selectedText(), strings.ReplaceAll(text, "\t", "    "); tidy(got) != tidy(want) {
			t.Fatalf("at %d, copied %q, want %q", width, got, want)
		}
		for _, p := range m.selected() {
			if shown := strings.ReplaceAll(ansi.Strip(ansi.Cut(m.lines[p.line], p.left, p.right)), "\r", ""); !strings.HasSuffix(p.text, shown) {
				t.Fatalf("at %d, row %d shows %q for %q", width, p.line, shown, p.text)
			}
		}
	}
}

var spacesAtBreaks = regexp.MustCompile(`[ \t\r]*(\n|$)`)

func tidy(text string) string { return spacesAtBreaks.ReplaceAllString(text, "$1") }

func TestATabDoesntShiftTheHighlight(t *testing.T) {
	m, copied := selecting(t, 60, nil)
	m.events(appended(1, "aaa\tbbb ccc ddd"))
	x, y := find(t, m, "bbb")
	multiClick(t, m, x, y, 2)
	if want := []string{"bbb"}; !slices.Equal(*copied, want) || !slices.Equal(highlighted(m), want) {
		t.Errorf("copied %q and highlighted %q, want %q", *copied, highlighted(m), want)
	}
}
