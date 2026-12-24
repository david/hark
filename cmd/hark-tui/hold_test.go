package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
)

const late = "Late one.\\n\\n```\\none\\ntwo\\nthree\\nfour\\nfive\\n```"

// talking is a session that is at work on a turn, after n messages, with a message queued below its Working… row.
func talking(t *testing.T, n, height int, now *time.Time) (*model, *[]string, *feeder) {
	t.Helper()
	m, copied := selecting(t, 40, now)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: height})
	m.messages(1, n)
	f := &feeder{m: m, e: events{position: int64(n)}}
	f.turn("start")
	f.add("message-received.v1", `{"messageId":"queued","from":"user","text":"queued words here"}`)
	return m, copied, f
}

func holdDrag(m *model, x0, y0, x1, y1 int) {
	m.Update(tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
}

func letGo(t *testing.T, m *model) {
	t.Helper()
	_, cmd := m.Update(tea.MouseReleaseMsg{X: m.sel.x, Y: m.sel.y, Button: tea.MouseLeft})
	perform(t, m, cmd)
}

// checkHeld checks that the text is highlighted, alone, in the row of the screen it was in.
func checkHeld(t *testing.T, m *model, when, text string, y int) {
	t.Helper()
	if got := highlighted(m); !slices.Equal(got, []string{text}) {
		t.Errorf("%s: highlighted %q, want %q", when, got, text)
		return
	}
	if _, now := find(t, m, text); now != y {
		t.Errorf("%s: %q moved from row %d to %d", when, text, y, now)
	}
}

func TestSelectedTextStaysInItsRowWhenTextArrivesAroundIt(t *testing.T) {
	for name, c := range map[string]struct{ messages, height int }{"more than a window": {20, 16}, "less than a window": {0, 40}} {
		for _, held := range []bool{true, false} {
			m, copied, f := talking(t, c.messages, c.height, nil)
			x, y := find(t, m, "words")
			holdDrag(m, x, y, x+4, y)
			if !held {
				letGo(t, m)
			}
			when := fmt.Sprintf("%s, held %v", name, held)
			checkHeld(t, m, when, "words", y)
			f.text("a1", "Soon.")
			checkHeld(t, m, when+", a short reply above", "words", y)
			f.text("a2", late)
			checkHeld(t, m, when+", a long reply above", "words", y)
			f.add("message-received.v1", `{"messageId":"another","from":"user","text":"below it"}`)
			checkHeld(t, m, when+", a message below", "words", y)
			f.end("completed")
			f.add("turn-started.v1", `{"messageIds":["queued"]}`)
			checkHeld(t, m, when+", delivered", "words", y)
			f.text("a3", late)
			checkHeld(t, m, when+", a reply below", "words", y)
			if held {
				letGo(t, m)
			}
			if want := []string{"words"}; !slices.Equal(*copied, want) {
				t.Errorf("%s: copied %q, want %q", when, *copied, want)
			}
		}
	}
}

func TestADragOverTheWorkingRowKeepsItsTextWhenTheTurnEnds(t *testing.T) {
	for name, c := range map[string]struct{ messages, height int }{"more than a window": {20, 16}, "less than a window": {0, 40}} {
		for _, up := range []bool{false, true} {
			m, copied := selecting(t, 40, nil)
			m.Update(tea.WindowSizeMsg{Width: 40, Height: c.height})
			m.messages(1, c.messages)
			f := &feeder{m: m, e: events{position: int64(c.messages)}}
			f.turn("start")
			f.text("a1", "some words")
			x0, y0 := find(t, m, "some words")
			x1, y1 := find(t, m, workingText)
			if up {
				holdDrag(m, x1, y1, x0, y0)
			} else {
				holdDrag(m, x0, y0, x1, y1)
			}
			when := fmt.Sprintf("%s, up %v", name, up)
			checkHeld(t, m, when, "some words", y0)
			f.end("completed")
			checkHeld(t, m, when+", ended", "some words", y0)
			letGo(t, m)
			checkHeld(t, m, when+", released", "some words", y0)
			if want := []string{"some words"}; !slices.Equal(*copied, want) {
				t.Errorf("%s: copied %q, want %q", when, *copied, want)
			}
		}
	}
}

func TestSelectedTextStaysInItsRowWhenTheTextAboveShrinks(t *testing.T) {
	m, _, f := talking(t, 0, 40, nil)
	for i := range 9 {
		f.call(fmt.Sprintf("c%d", i), fmt.Sprintf("Command %d", i), 0)
	}
	x, y := find(t, m, "words")
	holdDrag(m, x, y, x+4, y)
	f.text("a1", "Done.")
	if !strings.Contains(ansi.Strip(m.content), "Ran 9 commands") {
		t.Fatal("set up: the commands didn't fold")
	}
	checkHeld(t, m, "folded", "words", y)
	m.Update(tea.MouseMotionMsg{X: x - 1, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x + 9, Y: y, Button: tea.MouseLeft})
	checkHeld(t, m, "dragged on", "words here", y)
	letGo(t, m)
	press(m, 0, 0)
	if m.above != 0 || m.below != 0 || !strings.Contains(m.lines[0], "▅") {
		t.Errorf("once cleared, the empty rows stay: %d above, %d below", m.above, m.below)
	}
}

func TestADragOverTextThatArrivesBetweenItsEndsKeepsWhatItSelected(t *testing.T) {
	m, copied, f := talking(t, 0, 40, nil)
	x0, y0 := find(t, m, "start")
	x1, y1 := find(t, m, "queued")
	holdDrag(m, x0, y0, x1+5, y1)
	before := highlighted(m)
	f.text("a1", late)
	if got := highlighted(m); !slices.Equal(got, before) {
		t.Errorf("highlighted %q, want %q", got, before)
	}
	if _, y := find(t, m, "start"); y != y0 {
		t.Errorf("the drag's start moved from row %d to %d", y0, y)
	}
	letGo(t, m)
	if len(*copied) != 1 || strings.Contains((*copied)[0], "Late") || !strings.HasSuffix((*copied)[0], "queued") {
		t.Errorf("copied %q", *copied)
	}
}

func TestADragCopiesItsTextWhenTheRowItBeganInIsGone(t *testing.T) {
	m, copied, f := talking(t, 0, 40, nil)
	f.text("a1", "alpha beta")
	x, y := find(t, m, "alpha beta")
	_, working := find(t, m, "Working")
	holdDrag(m, 0, working, x, y)
	f.end("completed")
	if strings.Contains(ansi.Strip(m.content), "Working") {
		t.Fatal("set up: the row is still there")
	}
	checkHeld(t, m, "the row is gone", "alpha beta", y)
	m.Update(tea.MouseMotionMsg{X: x + 6, Y: y, Button: tea.MouseLeft})
	checkHeld(t, m, "dragged on", "beta", y)
	letGo(t, m)
	if len(*copied) != 1 || strings.TrimSpace((*copied)[0]) != "beta" {
		t.Errorf("copied %q", *copied)
	}
}

func TestADragFromBelowAReplyLeavesOutWhatArrivesLater(t *testing.T) {
	for _, messages := range []int{0, 20} {
		m, copied, f := talking(t, messages, 30, nil)
		f.text("a1", "one\\n\\nalpha beta")
		x, y := find(t, m, "alpha beta")
		holdDrag(m, 5, y+1, x, y)
		f.text("a1", "\\n\\nlater\\n\\nlast")
		m.Update(tea.MouseMotionMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
		checkHeld(t, m, "moved", "lpha beta", y)
		letGo(t, m)
		if want := []string{"lpha beta"}; !slices.Equal(*copied, want) {
			t.Errorf("copied %q, want %q", *copied, want)
		}
	}
}

func TestAPressBelowAGrowingReplyHoldsWhatIsAboveIt(t *testing.T) {
	m, copied, f := talking(t, 20, 30, nil)
	f.text("a1", "one\\n\\nalpha beta")
	x, y := find(t, m, "alpha beta")
	m.Update(tea.MouseClickMsg{X: 5, Y: y + 1, Button: tea.MouseLeft})
	f.text("a1", "\\n\\nlater\\n\\nlast")
	m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	checkHeld(t, m, "dragged up", "alpha beta", y)
	letGo(t, m)
	if len(*copied) != 1 || strings.TrimSpace((*copied)[0]) != "alpha beta" {
		t.Errorf("copied %q", *copied)
	}
}

func TestAnIndentedLineStaysInItsRowWhenAnotherWrapsAboveIt(t *testing.T) {
	m, _, f := talking(t, 20, 30, nil)
	f.add("message-received.v1", `{"messageId":"m9","from":"session:abc","text":"some words to wrap\n    alpha"}`)
	x, y := find(t, m, "alpha")
	holdDrag(m, 0, y, x+4, y)
	m.Update(titleMsg{"abc", "Some long title of it"})
	if _, now := find(t, m, "alpha"); now != y || len(highlighted(m)) != 1 {
		t.Errorf("moved from row %d to %d, highlighted %q", y, now, highlighted(m))
	}
}

func TestTheEmptyRowsAroundAShortConversationArentPartOfIt(t *testing.T) {
	setUp := func() (*model, *[]string, *feeder) {
		m, copied, f := talking(t, 0, 40, nil)
		for i := range 9 {
			f.call(fmt.Sprintf("c%d", i), fmt.Sprintf("Command %d", i), 0)
		}
		x, y := find(t, m, "words")
		drag(t, m, x, y, x+4, y)
		f.text("a1", "Done.")
		if m.above < 3 {
			t.Fatalf("set up: %d empty rows above", m.above)
		}
		*copied = nil
		return m, copied, f
	}
	m, copied, f := setUp()
	m.pad(-m.above)
	x, y := find(t, m, "start")
	holdDrag(m, 0, 1, x+4, y)
	letGo(t, m)
	if want := []string{"start"}; !slices.Equal(*copied, want) {
		t.Errorf("from above, copied %q, want %q", *copied, want)
	}

	m, copied, f = setUp()
	x, y = find(t, m, "start")
	m.sel = selection{dragging: true, anchor: m.point(0, 1), y: 1}
	f.text("a1", " More.\\n\\nAnd more.")
	if _, now := find(t, m, "start"); now != y {
		t.Errorf("pressed above, the conversation moved from row %d to %d", y, now)
	}
	if m.sel.anchor != m.point(0, 1) {
		t.Errorf("the press moved to line %d", m.sel.anchor.line)
	}
	m.Update(tea.MouseMotionMsg{X: x + 4, Y: y, Button: tea.MouseLeft})
	letGo(t, m)
	if want := []string{"start"}; !slices.Equal(*copied, want) {
		t.Errorf("pressed above before text arrived, copied %q, want %q", *copied, want)
	}

	var below []string
	for _, down := range []int{0, 4} {
		m, copied, f = talking(t, 0, 40, nil)
		x, y = find(t, m, "words")
		holdDrag(m, x, y, x+4, y)
		f.text("a1", late)
		if m.below < 6 {
			t.Fatalf("set up: %d empty rows below", m.below)
		}
		m.Update(tea.MouseMotionMsg{X: 5, Y: len(m.lines) - m.view.YOffset() + down, Button: tea.MouseLeft})
		letGo(t, m)
		below = append(below, *copied...)
	}
	if len(below) != 2 || below[0] != below[1] || strings.TrimSpace(below[0]) != "words here" {
		t.Errorf("into the rows below, copied %q", below)
	}
}

func TestASelectionInATableStaysWhenAColumnGetsWider(t *testing.T) {
	const table = "| x | y |\\n|---|---|\\n| alpha | b |\\n| c | d |\\n"
	for name, c := range map[string]struct {
		from, to string
		rows     []string
	}{
		"a cell":       {"alpha", "alpha", []string{"alpha"}},
		"several rows": {"x", "alpha", []string{"x", "├", "alpha"}},
		"whole rows":   {"│ alpha", "│ c", []string{"│ alpha", "│"}},
	} {
		m, copied, f := talking(t, 20, 30, nil)
		f.text("a1", table)
		x0, y0 := find(t, m, c.from)
		if name == "several rows" {
			x0, y0 = find(t, m, "│ x")
		}
		x1, y1 := find(t, m, c.to)
		if c.from == c.to {
			x1 += len(c.to) - 1
		}
		holdDrag(m, x0, y0, x1, y1)
		text, before := m.sel.text, highlighted(m)
		f.text("a1", "| much wider text | e |\\n")
		after := highlighted(m)
		if len(after) != len(before) || m.sel.text != text {
			t.Fatalf("%s: highlighted %q, was %q", name, after, before)
		}
		for i := range after {
			if strings.HasSuffix(before[i], "│") != strings.HasSuffix(after[i], "│") || strings.HasSuffix(before[i], "┤") != strings.HasSuffix(after[i], "┤") || strings.HasPrefix(before[i], "│") != strings.HasPrefix(after[i], "│") {
				t.Errorf("%s: highlighted %q, was %q", name, after[i], before[i])
			}
			if letters(after[i]) != letters(before[i]) {
				t.Errorf("%s: highlighted %q, was %q", name, after[i], before[i])
			}
		}
		if _, now := find(t, m, c.from); name == "a cell" && now != y0 {
			t.Errorf("the cell moved from row %d to %d", y0, now)
		}
		letGo(t, m)
		if want := []string{text}; !slices.Equal(*copied, want) {
			t.Errorf("%s: copied %q, want %q", name, *copied, want)
		}
	}
}

func TestAHalfWrittenTableRowIsntHighlightedAsItGrows(t *testing.T) {
	m, copied, f := talking(t, 20, 30, nil)
	f.text("a1", "| x | y |\\n|---|---|\\n| c | alpha")
	x, y := find(t, m, "│ c")
	holdDrag(m, x, y, 39, y)
	f.text("a1", "bet")
	if got := highlighted(m); len(got) != 1 || letters(got[0]) != "c alpha" {
		t.Errorf("highlighted %q", got)
	}
	letGo(t, m)
	if len(*copied) != 1 || letters((*copied)[0]) != "c alpha" {
		t.Errorf("copied %q", *copied)
	}
}

func letters(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(borders+" ", r) }), " ")
}

func TestClearingASelectionGoesBackToTheEndIfTheViewWasThere(t *testing.T) {
	for name, clear := range map[string]func(m *model){
		"a click":               func(m *model) { press(m, 3, 3) },
		"a click on the status": func(m *model) { press(m, 3, m.height-1) },
		"End":                   func(m *model) { m.press("end") },
		"Ctrl-End":              func(m *model) { m.press("ctrl+end") },
		"sending a message":     func(m *model) { m.enter("next") },
		"a resize":              func(m *model) { m.Update(tea.WindowSizeMsg{Width: 41, Height: 17}) },
		"the wheel": func(m *model) {
			for range 20 {
				m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
			}
		},
	} {
		m, _, f := talking(t, 20, 16, nil)
		x, y := find(t, m, "words")
		drag(t, m, x, y, x+4, y)
		f.text("a1", late)
		f.add("message-received.v1", `{"messageId":"another","from":"user","text":"below it"}`)
		if m.view.AtBottom() || m.atEnd || !strings.Contains(m.snapshot, "new messages (End)") {
			t.Fatalf("%s: set up: the view follows the end while text is selected", name)
		}
		clear(m)
		if !m.view.AtBottom() || !m.atEnd {
			t.Errorf("%s: the view isn't at the end", name)
		}
		if selected := m.sel.shown(); selected != (name == "the wheel") {
			t.Errorf("%s: still selected: %v", name, selected)
		}
		f.text("a1", " more\\n\\nand more")
		if !m.view.AtBottom() {
			t.Errorf("%s: the view doesn't follow new text again", name)
		}
	}
}

func TestClearingASelectionInAScrolledUpViewLeavesItThere(t *testing.T) {
	m, _, f := talking(t, 20, 16, nil)
	for range 5 {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	x, y := find(t, m, "message 1")
	offset := m.view.YOffset()
	for name, clear := range map[string]func(){"a click": func() { press(m, 3, 3) }, "a key": func() { m.typed("x") }} {
		drag(t, m, x, y, x+6, y)
		f.text("a1", late)
		checkHeld(t, m, name, "message", y)
		clear()
		f.text("a1", " more")
		if m.view.YOffset() != offset || m.sel.shown() {
			t.Errorf("%s moved the view from %d to %d", name, offset, m.view.YOffset())
		}
	}
}

func TestScrollingAwayWithTheWheelWhileTextIsSelectedStays(t *testing.T) {
	m, _, _ := talking(t, 20, 16, nil)
	x, y := find(t, m, "words")
	drag(t, m, x, y, x+4, y)
	for range 4 {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	offset := m.view.YOffset()
	press(m, 3, 3)
	if m.view.YOffset() != offset {
		t.Errorf("the click moved the view from %d to %d", offset, m.view.YOffset())
	}
}

func TestAClickThatSelectsNothingKeepsFollowing(t *testing.T) {
	m, copied, f := talking(t, 20, 16, nil)
	m.Update(tea.MouseClickMsg{X: 3, Y: 5, Button: tea.MouseLeft})
	f.text("a1", late)
	perform(t, m, func() tea.Msg { return tea.MouseReleaseMsg{X: 3, Y: 5, Button: tea.MouseLeft} })
	if !m.view.AtBottom() {
		t.Error("released, the view isn't at the end")
	}
	f.text("a1", "\\n\\nmore")
	if !m.view.AtBottom() || len(*copied) != 0 {
		t.Errorf("the view doesn't follow new text, or the click copied %q", *copied)
	}
}

func TestADragAtAnEdgeScrollsAlsoWhenTextArrives(t *testing.T) {
	m, _, f := talking(t, 20, 16, nil)
	x, y := find(t, m, "words")
	offset := m.view.YOffset()
	holdDrag(m, x+4, y, x, 0)
	for range 5 {
		m.Update(dragTick(m.dragTicks))
	}
	if got := offset - m.view.YOffset(); got != 6 {
		t.Errorf("scrolled up %d rows, want 6", got)
	}
	first := highlighted(m)[0]
	row := m.topLine()
	f.text("a1", late)
	if got := highlighted(m); got[0] != first || m.topLine() != row {
		t.Errorf("text below moved the drag: %q at the top, was %q", m.topLine(), row)
	}
	m.Update(dragTick(m.dragTicks))
	if m.topLine() == row && highlighted(m)[0] == first && offset-m.view.YOffset() != 7 {
		t.Error("it doesn't scroll on")
	}
	m.Update(tea.MouseMotionMsg{X: x, Y: 30, Button: tea.MouseLeft})
	for range 60 {
		m.Update(dragTick(m.dragTicks))
	}
	if !m.showsEnd() {
		t.Error("held at the bottom edge, it doesn't reach the end")
	}
}

func TestTextStaysSelectedForAsLongAsItReadsTheSame(t *testing.T) {
	stream := func(before, after string) func(*model, *feeder) (string, func()) {
		return func(m *model, f *feeder) (string, func()) {
			f.text("a1", before)
			return "alpha beta", func() { f.text("a1", after) }
		}
	}
	for name, c := range map[string]struct {
		change func(m *model, f *feeder) (string, func())
		stays  bool
	}{
		"a reply that grows":           {stream("say alpha beta", " gamma and enough more words to wrap over rows\\n\\n- a\\n- b"), true},
		"a list that gets looser":      {stream("- one\\n- alpha beta\\n", "\\n- three"), true},
		"text that turns bold":         {stream("say **alpha beta", "** now"), false},
		"text that turns into a table": {stream("| x | alpha beta |\\n", "|---|---|\\n| 1 | 2 |"), false},
		"a command that ends": {func(m *model, f *feeder) (string, func()) {
			f.call("c1", "Run alpha beta")
			return "alpha beta", func() { f.add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":1}`) }
		}, true},
		"a command that folds": {func(m *model, f *feeder) (string, func()) {
			f.call("c1", "Run alpha beta", 0)
			f.call("c2", "Run more", 0)
			return "alpha beta", func() { f.text("a1", "done") }
		}, false},
		"a sender's name that arrives": {func(m *model, f *feeder) (string, func()) {
			f.add("message-received.v1", `{"messageId":"mine","from":"session:abc","text":"say alpha beta and then more words"}`)
			return "alpha beta", func() { m.Update(titleMsg{"abc", "T"}) }
		}, true},
		"a message that is received": {func(m *model, f *feeder) (string, func()) {
			m.enter("say alpha beta")
			m.Update(sentMsg{send: m.pending[0], messageID: "mine"})
			return "alpha beta", func() {
				f.add("message-received.v1", `{"messageId":"mine","from":"user","text":"say alpha beta"}`)
			}
		}, true},
		"a message received before its answer": {func(m *model, f *feeder) (string, func()) {
			m.enter("say alpha beta")
			return "alpha beta", func() {
				f.e.position++
				m.events(client.Event{Position: f.e.position, Type: "message-received.v1", Data: []byte(`{"messageId":"mine","from":"user","text":"say alpha beta"}`), Metadata: []byte(`{"actor":"user","client":"hark-tui"}`)})
				if len(m.pending) != 0 {
					t.Fatal("set up: still being sent")
				}
			}
		}, true},
		"a message that isn't sent": {func(m *model, f *feeder) (string, func()) {
			m.enter("say alpha beta")
			return "alpha beta", func() { m.Update(sentMsg{send: m.pending[0], err: errors.New("boom")}) }
		}, true},
	} {
		for _, held := range []bool{true, false} {
			m, copied, f := talking(t, 20, 30, nil)
			text, change := c.change(m, f)
			x, y := find(t, m, text)
			holdDrag(m, x, y, x+len(text)-1, y)
			if !held {
				letGo(t, m)
				*copied = nil
			}
			change()
			if c.stays {
				checkHeld(t, m, name, text, y)
				if held {
					letGo(t, m)
				}
				if want := []string{text}; held && !slices.Equal(*copied, want) {
					t.Errorf("%s: copied %q, want %q", name, *copied, want)
				}
				continue
			}
			if got := highlighted(m); len(got) != 0 {
				t.Errorf("%s: still highlighted: %q", name, got)
			}
			if held {
				letGo(t, m)
			}
			if len(*copied) != 0 || !m.atEnd || !m.view.AtBottom() {
				t.Errorf("%s, held %v: copied %q, or not back at the end", name, held, *copied)
			}
		}
	}
}

func TestASelectionInYourMessageStaysWhileItIsSent(t *testing.T) {
	const text = "**say** `alpha` beta\n- one *two*\n- three\n- four\n- five"
	for name, c := range map[string]struct{ from, to, want, more string }{
		"in a row":      {"alpha", "beta", "alpha beta", "alpha beta\n· one two"},
		"over rows":     {"say", "one", "say alpha beta\n· one", "say alpha beta\n· one two"},
		"through the …": {"· one", "three…", "· one two\n· three", "· one two"},
	} {
		for _, dragOn := range []bool{false, true} {
			m, copied, f := talking(t, 20, 30, nil)
			m.enter(text)
			x0, y0 := find(t, m, c.from)
			x1, y1 := find(t, m, c.to)
			x1 += ansi.StringWidth(c.to) - 1
			holdDrag(m, x0, y0, x1, y1)
			before, colours := highlighted(m), m.content
			m.Update(sentMsg{send: m.pending[0], messageID: "mine"})
			f.add("message-received.v1", `{"messageId":"mine","from":"user","text":`+strconv.Quote(text)+`}`)
			f.end("completed")
			f.add("turn-started.v1", `{"messageIds":["queued","mine"]}`)
			if len(m.pending) != 0 || m.content == colours {
				t.Fatal("set up: it wasn't received")
			}
			if got := highlighted(m); !slices.Equal(got, before) {
				t.Errorf("%s: highlighted %q, was %q", name, got, before)
			}
			if _, now := find(t, m, c.from); now != y0 {
				t.Errorf("%s: moved from row %d to %d", name, y0, now)
			}
			want := c.want
			if dragOn {
				x, y := find(t, m, "two")
				m.Update(tea.MouseMotionMsg{X: x + 2, Y: y, Button: tea.MouseLeft})
				want = c.more
			}
			letGo(t, m)
			if !slices.Equal(*copied, []string{want}) {
				t.Errorf("%s, dragged on %v: copied %q, want %q", name, dragOn, *copied, want)
			}
		}
	}
}

func TestASelectionInASessionsMessageStaysWhenItsNameArrives(t *testing.T) {
	for _, text := range []string{"say **alpha** beta", "say **alpha** beta\n\n```\ncode\n```"} {
		m, copied, f := talking(t, 20, 30, nil)
		f.add("message-received.v1", `{"messageId":"m9","from":"session:abc","text":`+strconv.Quote(text)+`}`)
		x, y := find(t, m, "alpha beta")
		holdDrag(m, x, y, x+9, y)
		m.Update(titleMsg{"abc", "A title that takes a row of its own"})
		checkHeld(t, m, "named", "alpha beta", y)
		letGo(t, m)
		if want := []string{"alpha beta"}; !slices.Equal(*copied, want) {
			t.Errorf("copied %q, want %q", *copied, want)
		}
	}
}

func TestSelectedWordsStayHighlightedWhenTheyWrap(t *testing.T) {
	m, copied, f := talking(t, 0, 30, nil)
	f.text("a1", "some words that nearly fill a row alp")
	x, y := find(t, m, "row alp")
	drag(t, m, x, y, x+6, y)
	f.text("a1", "habetical")
	if got, want := highlighted(m), []string{"row", "alp"}; !slices.Equal(got, want) {
		t.Errorf("highlighted %q, want %q", got, want)
	}
	if want := []string{"row alp"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestAMultiClickCopiesWhatItHighlightedWhenTheTextChangesFirst(t *testing.T) {
	m, copied, f := talking(t, 20, 16, nil)
	x, y := find(t, m, "words")
	press(m, x, y)
	due := press(m, x, y)
	f.text("a1", late)
	checkHeld(t, m, "double-clicked", "words", y)
	perform(t, m, due)
	f.text("a1", "\\n\\nsay **alpha")
	x, y = find(t, m, "alpha")
	press(m, x, y)
	due = press(m, x, y)
	f.text("a1", "** beta")
	perform(t, m, due)
	if want := []string{"words", "**alpha"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestAMultiClickGoesOnWhenTextArrivesBetweenItsClicks(t *testing.T) {
	m, copied, f := talking(t, 20, 16, nil)
	x, y := find(t, m, "words")
	press(m, x, y)
	f.text("a1", late)
	if _, now := find(t, m, "words"); now != y {
		t.Fatalf("set up: the message moved from row %d to %d", y, now)
	}
	press(m, x, y)
	_, cmd := m.Update(copyDue(m.copyTicks))
	perform(t, m, cmd)
	if want := []string{"words"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestADragOverNoTextCopiesNothing(t *testing.T) {
	m, copied := selecting(t, 60, nil)
	m.events(fromSession(1, "m1", "its words"), appended(2, "one\n\ntwo"))
	x, y := find(t, m, "its words")
	for name, at := range map[string][4]int{
		"a band's edge":    {0, y - 1, 30, y - 1},
		"the sender":       {5, y, 12, y},
		"the band's blank": {x + 12, y, x + 20, y},
		"a blank row":      {0, m.starts[1] + 1, 9, m.starts[1] + 1},
		"between entries":  {0, m.starts[1] - 1, 9, m.starts[1] - 1},
		"below everything": {0, len(m.lines) + 2, 9, len(m.lines) + 5},
	} {
		drag(t, m, at[0], at[1], at[2], at[3])
		if len(*copied) != 0 || m.sel.active() || !m.atEnd {
			t.Errorf("%s: copied %q, selected %v", name, *copied, m.sel.active())
		}
		*copied = nil
	}
}

func TestADragRightAfterAClickSelectsWhatItCovers(t *testing.T) {
	for _, clicks := range []int{1, 2, 3} {
		m, copied := selecting(t, 40, nil)
		m.events(appended(1, "one two three four\nfive six"))
		x, y := find(t, m, "two")
		var due []tea.Cmd
		for range clicks {
			due = append(due, press(m, x, y))
		}
		drag(t, m, x, y, x+8, y)
		for _, cmd := range due {
			perform(t, m, cmd)
		}
		if want := []string{"two three"}; !slices.Equal(*copied, want) || !slices.Equal(highlighted(m), want) {
			t.Errorf("after %d clicks, copied %q and highlighted %q, want %q", clicks, *copied, highlighted(m), want)
		}
	}
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "one\ntwo"))
	press(m, 1, 0)
	drag(t, m, 1, 0, 1, 1)
	if want := []string{"one\nt"}; !slices.Equal(*copied, want) {
		t.Errorf("straight down, copied %q, want %q", *copied, want)
	}
}

func TestAJitterDoesntBreakAMultiClick(t *testing.T) {
	for _, top := range []bool{false, true} {
		for n, want := range map[int]string{2: "two", 3: "one two three.", 4: "one two three. Four."} {
			m, copied := selecting(t, 40, nil)
			m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
			m.events(appended(1, strings.Repeat("before\n\n", 20)+"one two three. Four."+strings.Repeat("\n\nafter", 20)))
			for find := 0; !strings.Contains(m.topLine(), "one two") && find < 90; find++ {
				m.view.ScrollUp(1)
			}
			if !top {
				m.view.ScrollUp(2)
			}
			m.atEnd = false
			x, y := find(t, m, "two")
			offset := m.view.YOffset()
			var due []tea.Cmd
			for i := range n {
				by := 1 - 2*(i%2)
				m.Update(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
				m.Update(tea.MouseMotionMsg{X: x + 1 + by, Y: y, Button: tea.MouseLeft})
				_, cmd := m.Update(tea.MouseReleaseMsg{X: x + 1 + by, Y: y, Button: tea.MouseLeft})
				due = append(due, cmd)
			}
			_, cmd := m.Update(copyDue(m.copyTicks))
			perform(t, m, cmd)
			for _, cmd := range due {
				perform(t, m, cmd)
			}
			if !slices.Equal(*copied, []string{want}) || m.view.YOffset() != offset {
				t.Errorf("%d clicks, in the top row %v: copied %q, want %q; scrolled %d", n, top, *copied, want, m.view.YOffset()-offset)
			}
		}
	}
}

func TestAShortQuickDragStillCopies(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(appended(1, "if x"))
	drag(t, m, 1, 0, 2, 0)
	if want := []string{"if"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

// Whatever arrives while the mouse moves, what is highlighted is what was selected, and it stays in its row.
func TestASelectionHoldsThroughAnything(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	texts := append([]string{"one two three. Four five six seven eight nine", "**bold", "** `code", "`\n\n- item\n- other\n", "\n| a | b |\n|---|---|\n| c | d |", "\n| a wider cell | e |", "\n```\ncode\tline\n", "```\n\nafter ", " tail"}, brokenCodes...)
	survived := 0
	for range 300 {
		now := time.Unix(1000, 0)
		m, _ := selecting(t, 6+random.IntN(50), &now)
		m.Update(tea.WindowSizeMsg{Width: m.width, Height: 6 + random.IntN(30)})
		f := &feeder{m: m}
		x, y := 0, 0
		for i := range 60 {
			before, copyable, offset := m.sel, m.sel.text, m.view.YOffset()
			var words string
			row := -1
			for _, p := range m.sel.pieces {
				if at := p.line - offset; at >= 0 && at < m.view.Height() {
					row = at
					words = ansi.Strip(ansi.Cut(strings.ReplaceAll(m.lines[p.line], "\t", "    "), p.left, p.right))
					break
				}
			}
			arrived := true
			text := fmt.Sprintf("%q", texts[random.IntN(len(texts))])
			text = strings.ReplaceAll(text, `\x1b`, `\u001b`)
			switch random.IntN(14) {
			case 0:
				f.add("message-received.v1", fmt.Sprintf(`{"messageId":"m%d","from":"user","text":%s}`, i, text))
			case 1:
				f.add("message-received.v1", fmt.Sprintf(`{"messageId":"m%d","from":"session:abc","text":%s}`, i, text))
			case 2:
				f.add("turn-started.v1", fmt.Sprintf(`{"messageIds":["m%d","m%d","m%d"]}`, i-1, i-2, i-3))
			case 3, 4, 5:
				f.add("assistant-text-appended.v1", fmt.Sprintf(`{"messageId":"a%d","text":%s}`, i/20, text))
			case 6:
				f.add("tool-call-requested.v1", fmt.Sprintf(`{"toolCallId":"c%d","description":%s}`, i, text))
				f.add("tool-call-completed.v1", fmt.Sprintf(`{"toolCallId":"c%d","exitCode":0}`, i-random.IntN(9)))
			case 7:
				f.end("completed")
			default:
				arrived = false
				switch random.IntN(9) {
				case 0, 1:
					now = now.Add(time.Duration(random.IntN(2)) * time.Second)
					x, y = random.IntN(m.width), random.IntN(m.view.Height())
					m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				case 2:
					m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				case 3, 4, 5:
					m.Update(tea.MouseMotionMsg{X: random.IntN(m.width), Y: random.IntN(m.height), Button: tea.MouseLeft})
				case 6:
					m.Update(tea.MouseReleaseMsg{X: random.IntN(m.width), Y: random.IntN(m.height), Button: tea.MouseLeft})
				case 7:
					m.Update(dragTick(m.dragTicks))
				case 8:
					m.Update(tea.MouseWheelMsg{Button: []tea.MouseButton{tea.MouseWheelUp, tea.MouseWheelDown}[random.IntN(2)]})
				}
			}
			m.View()
			if m.sel.shown() == (m.sel.text == "") {
				t.Fatalf("selected %d pieces with the text %q", len(m.sel.pieces), m.sel.text)
			}
			if !arrived || !before.shown() || !m.sel.shown() {
				continue
			}
			survived++
			if m.sel.text != copyable {
				t.Fatalf("new text changed the selection from %q to %q", copyable, m.sel.text)
			}
			if row < 0 || m.atEnd {
				continue
			}
			at := slices.IndexFunc(m.sel.pieces, func(p piece) bool { return p.line-m.view.YOffset() == row })
			if at < 0 {
				t.Fatalf("%q isn't in row %d any more", words, row)
			}
			p := m.sel.pieces[at]
			got := ansi.Strip(ansi.Cut(strings.ReplaceAll(m.lines[p.line], "\t", "    "), p.left, p.right))
			if !strings.HasPrefix(letters(words), letters(got)) {
				t.Fatalf("%q in row %d became %q", words, row, got)
			}
		}
	}
	if survived < 500 {
		t.Errorf("only %d selections saw new text", survived)
	}
}
