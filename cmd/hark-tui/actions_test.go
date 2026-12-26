package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The selection menu as drawn, where colour marks its keys, and as the plain view prints it.
const (
	drawnMenu = "copy · quote"
	plainMenu = "[c]opy · [q]uote"
)

func (m *model) bottomRow() string {
	return strings.TrimSpace(ansi.Strip(m.statusRow()))
}

// checkMenu checks that the bottom row shows the menu alone, and text is highlighted, or neither.
func checkMenu(t *testing.T, m *model, when string, open bool) {
	t.Helper()
	if row := m.bottomRow(); (row == drawnMenu) != open || strings.Contains(row, "quote") != open || (m.statusText() == plainMenu) != open {
		t.Errorf("%s: the bottom row is %q, and plain %q, want the menu: %v", when, row, m.statusText(), open)
	}
	if got := highlighted(m); (len(got) > 0) != open {
		t.Errorf("%s: highlighted %q", when, got)
	}
}

// selectWords selects "words" in the message that waits for the running turn's end.
func selectWords(t *testing.T, height int) (*model, *[]string, *feeder) {
	t.Helper()
	m, copied, f := talking(t, 20, height, nil)
	x, y := find(t, m, "words")
	drag(t, m, x, y, x+4, y)
	checkMenu(t, m, "set up", true)
	return m, copied, f
}

func TestFinishingASelectionShowsTheMenuAndCopiesNothing(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "One two. Three four."))
	normal := m.bottomRow()
	holdDrag(m, 0, 0, 6, 0)
	if got := m.bottomRow(); got != normal {
		t.Errorf("still dragging, the bottom row is %q, want %q", got, normal)
	}
	letGo(m)
	checkMenu(t, m, "a drag", true)
	for n := 2; n <= 4; n++ {
		m.clicks = clicks{}
		perform(t, m, press(m, 5, 0))
		checkMenu(t, m, "a click", false)
		if got := m.bottomRow(); got != normal {
			t.Errorf("after a click, the bottom row is %q, want %q", got, normal)
		}
		for range n - 1 {
			perform(t, m, press(m, 5, 0))
		}
		checkMenu(t, m, "a multi-click", true)
	}
	if len(*copied) != 0 {
		t.Errorf("copied %q", *copied)
	}
}

func TestTheMenuStaysThroughEveryPressOfAMultiClick(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "One two. Three four."))
	check := func(when string, open bool) {
		t.Helper()
		checkMenu(t, m, when, open)
		view := m.View().Content
		if shown := strings.Contains(ansi.Strip(view), drawnMenu); shown != open || reversed.MatchString(view) != open {
			t.Errorf("%s: the screen shows the menu: %v, and a highlight: %v; want %v", when, shown, reversed.MatchString(view), open)
		}
	}
	for n := 1; n <= 5; n++ {
		m.Update(tea.MouseClickMsg{X: 5, Y: 0, Button: tea.MouseLeft})
		check(fmt.Sprintf("press %d", n), n > 1)
		m.Update(tea.MouseReleaseMsg{X: 5, Y: 0, Button: tea.MouseLeft})
		check(fmt.Sprintf("release %d", n), n > 1)
	}
	m.Update(tea.MouseClickMsg{X: 12, Y: 0, Button: tea.MouseLeft})
	check("a press elsewhere", false)
}

func TestAHeldMultiClickLeavesNoMenuWithoutASelection(t *testing.T) {
	m, _, f := talking(t, 20, 16, nil)
	f.text("a1", "say **alpha")
	x, y := find(t, m, "say")
	multiClick(t, m, x, y, 2)
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	checkMenu(t, m, "held", true)
	f.text("a1", "** now")
	checkMenu(t, m, "its text changing", false)
}

func TestAMenusKeysHaveAColourOfTheirOwn(t *testing.T) {
	m, _, _ := selectWords(t, 16)
	const grey, orange, reset = "\x1b[38;2;168;153;132m", "\x1b[1;38;2;254;128;25m", "\x1b[m"
	none := grey + reset
	want := none + orange + "c" + reset + grey + "opy" + reset + grey + " · " + reset + none + orange + "q" + reset + grey + "uote" + reset
	if got := m.statusLine(80); got != want {
		t.Errorf("drawn as\n%q, want\n%q", got, want)
	}
	for width := 1; width < ansi.StringWidth(drawnMenu); width++ {
		line := m.statusLine(width)
		if got := ansi.StringWidth(line); got != width {
			t.Errorf("at %d columns it is %d wide: %q", width, got, line)
		}
		if line[strings.LastIndex(line, "\x1b["):] != reset {
			t.Errorf("at %d columns a style is left on: %q", width, line)
		}
	}
}

func TestCCopiesTheHighlightedTextAndClosesTheMenu(t *testing.T) {
	m, copied, f := selectWords(t, 16)
	f.text("a1", late)
	checkMenu(t, m, "text arrived", true)
	copySelected(t, m)
	checkMenu(t, m, "copied", false)
	if want := []string{"words"}; !slices.Equal(*copied, want) || m.input.Value() != "" {
		t.Errorf("copied %q, want %q; the input holds %q", *copied, want, m.input.Value())
	}
}

func TestQQuotesTheHighlightedTextAtTheEndOfTheInput(t *testing.T) {
	for name, c := range map[string]struct{ input, reply, want string }{
		"an empty input": {"", "one", "> one\n\n"},
		"text":           {"hello\nyou", "one", "hello\nyou\n> one\n\n"},
		"a new line":     {"hello\n", "one", "hello\n> one\n\n"},
		"paragraphs":     {"", "one long line that wraps over the rows\n\ntwo\nthree", "> one long line that wraps over the rows\n>\n> two\n> three\n\n"},
		"code":           {"", "```\nif x {\n\n    y\n}\n```", "> if x {\n>\n>     y\n> }\n\n"},
	} {
		m, copied := selecting(t, 26, nil)
		m.events(appended(1, c.reply))
		m.typed(c.input)
		m.input.MoveToBegin()
		drag(t, m, 0, 0, 25, m.ends[0]-1)
		m.typed("q")
		if got := m.input.Value(); got != c.want {
			t.Errorf("%s: the input holds %q, want %q", name, got, c.want)
		}
		if line := m.input.Line(); line != strings.Count(c.want, "\n") || m.input.Column() != 0 {
			t.Errorf("%s: the cursor is at line %d, column %d", name, line, m.input.Column())
		}
		checkMenu(t, m, name, false)
		if len(*copied) != 0 {
			t.Errorf("%s: copied %q", name, *copied)
		}
	}
}

func TestQuotingTwiceKeepsBothInOrder(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "one two"))
	multiClick(t, m, 2, 0, 2)
	m.typed("q")
	multiClick(t, m, 6, 0, 2)
	checkMenu(t, m, "selected again", true)
	m.typed("q")
	if got, want := m.input.Value(), "> one\n\n> two\n\n"; got != want {
		t.Errorf("the input holds %q, want %q", got, want)
	}
}

func TestEscClosesTheMenuBeforeItInterrupts(t *testing.T) {
	m, _, _ := selectWords(t, 16)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	perform(t, m, cmd)
	checkMenu(t, m, "Esc", false)
	calls := m.api.(*fakeAPI)
	if calls.interrupts != 0 {
		t.Error("the first Esc interrupted the turn")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	perform(t, m, cmd)
	if calls.interrupts != 1 {
		t.Errorf("the second Esc interrupted %d times, want once", calls.interrupts)
	}
}

func TestOnlyItsKeysAndEscWorkWhileAMenuIsOpen(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.pasteImage(t, picture(t, 20, 10, color.White))
	f := &feeder{m: m}
	m.typed("draft")
	m.messages(1, 30)
	f.e.position = 30
	f.turn("start")
	m.paster = func() ([]byte, error) { return picture(t, 30, 10, color.Black), nil }
	for range 3 {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	x, y := find(t, m, "message")
	drag(t, m, x, y, x+6, y)
	draft, images, offset := m.input.Value(), m.draftNumbers(), m.view.YOffset()
	line, column := m.input.Line(), m.input.Column()
	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Code: 'x', Text: "x"},
		tea.KeyPressMsg{Code: 'C', Text: "C"},
		tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: tea.KeyEnter},
		tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift},
		tea.KeyPressMsg{Code: tea.KeyBackspace},
		tea.KeyPressMsg{Code: tea.KeyPgUp},
		tea.KeyPressMsg{Code: tea.KeyPgDown},
		tea.KeyPressMsg{Code: tea.KeyEnd},
		tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: tea.KeyLeft},
		tea.PasteMsg{Content: "can"},
	} {
		_, cmd := m.Update(msg)
		if cmd != nil {
			t.Errorf("%v has something to do", msg)
		}
		checkMenu(t, m, "a key or paste", true)
		if m.input.Value() != draft || m.input.Line() != line || m.input.Column() != column || !slices.Equal(m.draftNumbers(), images) {
			t.Fatalf("%v changed the draft from %q to %q", msg, draft, m.input.Value())
		}
		if m.view.YOffset() != offset || len(m.pending) != 0 || m.ctx.Err() != nil {
			t.Fatalf("%v scrolled, sent or quit", msg)
		}
	}
	if len(*copied) != 0 {
		t.Errorf("copied %q", *copied)
	}
}

func TestOnceTheMenuIsClosedKeysAndPastesWorkAgain(t *testing.T) {
	m, _, _ := selectWords(t, 16)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.typed("cq")
	m.Update(tea.PasteMsg{Content: " pasted"})
	if got := m.input.Value(); got != "cq pasted" {
		t.Errorf("the input holds %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.ctx.Err() == nil {
		t.Error("Ctrl-C doesn't quit")
	}
}

func TestTheWheelKeepsTheMenuOpen(t *testing.T) {
	m, _, _ := selectWords(t, 16)
	bottom := m.view.YOffset()
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.view.YOffset() >= bottom {
		t.Error("the wheel didn't scroll")
	}
	checkMenu(t, m, "the wheel", true)
}

func TestAKeyDuringADragKeepsItsText(t *testing.T) {
	m, copied, _ := talking(t, 20, 16, nil)
	x, y := find(t, m, "words")
	holdDrag(m, x, y, x+4, y)
	m.typed("x")
	m.press("pgup")
	letGo(m)
	copySelected(t, m)
	if want := []string{"words"}; !slices.Equal(*copied, want) || m.input.Value() != "x" {
		t.Errorf("copied %q, want %q; the input holds %q", *copied, want, m.input.Value())
	}
}

func TestAMessageWaitsForTheMenuToClose(t *testing.T) {
	m, _, _ := selectWords(t, 16)
	x, y := find(t, m, "words")
	m.say("still here")
	checkMenu(t, m, "a message arrived", true)
	m.typed("x")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := m.bottomRow(); got != "still here" {
		t.Errorf("the menu closed: the bottom row is %q", got)
	}
	drag(t, m, x, y, x+4, y)
	m.Update(noticeExpired(m.noticeID))
	checkMenu(t, m, "the message expired", true)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := m.bottomRow(); strings.Contains(got, "still here") || !strings.Contains(got, "opus") {
		t.Errorf("the message expired and the menu closed: the bottom row is %q", got)
	}
}

func TestCopyingShowsCopiedAloneAndThenTheStatusBar(t *testing.T) {
	m, _, _ := selectWords(t, 16)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	normal := m.statusRow()
	x, y := find(t, m, "words")
	drag(t, m, x, y, x+4, y)
	copySelected(t, m)
	if got := m.bottomRow(); got != "copied" {
		t.Errorf("the bottom row is %q", got)
	}
	m.Update(noticeExpired(m.noticeID))
	if got := m.statusRow(); got != normal {
		t.Errorf("then it is %q, want %q", got, normal)
	}
}

func TestAnActionOnSelectedTextDoesNothingWithoutAny(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "one two"))
	m.typed("draft")
	for name := range actions {
		if cmd := m.run(name); cmd != nil {
			t.Errorf("%s has something to do", name)
		}
		m.Update(nil)
		checkMenu(t, m, name, false)
	}
	if len(*copied) != 0 || m.input.Value() != "draft" {
		t.Errorf("copied %q, and the input holds %q", *copied, m.input.Value())
	}
}

func TestTheMenuGoesWithTheSelection(t *testing.T) {
	for name, clear := range map[string]func(m *model, f *feeder){
		"a click":               func(m *model, _ *feeder) { press(m, 3, 3) },
		"a click on the status": func(m *model, _ *feeder) { press(m, 3, m.height-1) },
		"a resize":              func(m *model, _ *feeder) { m.Update(tea.WindowSizeMsg{Width: 60, Height: 17}) },
		"its text changing":     func(_ *model, f *feeder) { f.text("a1", "** now") },
	} {
		m, _, f := talking(t, 20, 16, nil)
		m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
		f.text("a1", "say **alpha")
		normal := m.bottomRow()
		x, y := find(t, m, "alpha")
		drag(t, m, x-2, y, x+4, y)
		checkMenu(t, m, name+", set up", true)
		clear(m, f)
		checkMenu(t, m, name, false)
		if got := m.bottomRow(); got != normal {
			t.Errorf("%s: the bottom row is %q, want %q", name, got, normal)
		}
		x, y = find(t, m, "alpha")
		drag(t, m, x, y, x+4, y)
		checkMenu(t, m, name+", selected again", true)
	}
}

func TestEveryMenusKeysRunActions(t *testing.T) {
	for name, menu := range menus {
		for _, entry := range menu {
			if a, ok := actions[entry.action]; !ok || !strings.Contains(a.label, entry.key) {
				t.Errorf("%s: %s is for %q, labelled %q", name, entry.key, entry.action, a.label)
			}
		}
	}
}

func TestSelectedTextHoldsStillWhileTheTurnGoesOn(t *testing.T) {
	for name, c := range map[string]struct {
		text, want string
		clicks     int
		scrolled   bool
	}{
		"a word of the reply":        {"reply", "reply", 2, false},
		"a line of the reply":        {"reply 38.", "reply 38.", 1, false},
		"the message, scrolled back": {"ask 2.", "ask 2.", 1, true},
		"a line, scrolled up":        {"reply 14.", "reply 14.", 1, true},
	} {
		for _, key := range []string{"c", "q", "esc"} {
			when := fmt.Sprintf("%s, %s", name, key)
			m, copied := answered(t, numbered("ask", 5))
			f := &feeder{m: m, e: events{position: 2}}
			f.add("turn-started.v1", `{"messageIds":["m0"]}`)
			if c.text == "ask 2." {
				m.scrollTo(0)
			} else if c.scrolled {
				m.scrollTo(m.ends[0] + 10)
			}
			x, y := find(t, m, c.text)
			if c.clicks > 1 {
				multiClick(t, m, x, y, c.clicks)
			} else {
				drag(t, m, x, y, x+len(c.text)-1, y)
			}
			checkMenu(t, m, when, true)
			offset, before := m.view.YOffset(), strings.Split(m.View().Content, "\n")[:y+1]
			if !strings.Contains(before[y], "\x1b[7m"+c.want+"\x1b[") {
				t.Fatalf("%s: %q isn't highlighted in %q", when, c.want, before[y])
			}
			held := func(step string) {
				t.Helper()
				checkMenu(t, m, when+", "+step, true)
				if after := strings.Split(m.View().Content, "\n")[:y+1]; !slices.Equal(after, before) {
					t.Errorf("%s, %s: the screen changed to\n%q\nfrom\n%q", when, step, after, before)
				}
			}
			f.text("a1", late)
			held("the reply grew")
			f.end("completed")
			held("the turn ended")
			m.events(fromYou(100, "m9", "the next question"))
			f.e.position = 100
			f.add("turn-started.v1", `{"messageIds":["m9"]}`)
			f.text("a9", strings.ReplaceAll(numbered("next line", 40), "\n", `\n`))
			held("the next message was answered")

			press := tea.KeyPressMsg{Code: rune(key[0]), Text: key}
			if key == "esc" {
				press = tea.KeyPressMsg{Code: tea.KeyEscape}
			}
			_, cmd := m.Update(press)
			perform(t, m, cmd)
			if key == "c" && !slices.Equal(*copied, []string{c.want}) || key == "q" && m.input.Value() != "> "+c.want+"\n\n" {
				t.Errorf("%s: copied %q, and the input holds %q", when, *copied, m.input.Value())
			}
			if len(highlighted(m)) != 0 || m.atEnd == c.scrolled || c.scrolled && m.view.YOffset() != offset {
				t.Errorf("%s: cleared, highlighted %q, at the end: %v, scrolled %d", when, highlighted(m), m.atEnd, m.view.YOffset()-offset)
			}
		}
	}
}
