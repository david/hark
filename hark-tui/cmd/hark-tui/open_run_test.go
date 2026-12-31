package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// clicking is a model on a clock of its own, so that clicks are single unless the test means otherwise.
func clicking(t *testing.T, width, height int) (*model, *feeder, *time.Time) {
	t.Helper()
	m, now := testModel(t, &fakeAPI{}), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m, &feeder{m: m}, &now
}

func clickOn(t *testing.T, m *model, now *time.Time, text string) (y int) {
	t.Helper()
	*now = now.Add(time.Second)
	x, y := find(t, m, text)
	press(m, x, y)
	return y
}

func checkRow(t *testing.T, m *model, when, text string, want int) {
	t.Helper()
	if _, y := find(t, m, text); y != want {
		t.Errorf("%s: %q is in row %d, want %d:\n%s", when, text, y, want, ansi.Strip(m.view.View()))
	}
}

func numberedCalls(f *feeder, n int) {
	for i := range n {
		f.call(fmt.Sprintf("n%d", i), fmt.Sprintf("Call %d", i), 0)
	}
}

func TestAClickOpensACollapsedBandAndAClickOnItsLineClosesIt(t *testing.T) {
	m, f, now := clicking(t, 80, 24)
	threeCalls(f, 0)()
	f.text("a1", "done")
	f.end("completed")
	const line = "█≡  Ran 3 commands                                               1m06s · ~04.4k█\n"
	const calls = "" +
		"█≡  Load the guidelines                                           12ms · ~03.2k█\n" +
		"█≡  Run the unit tests                                           1m05s · ~00.8k█\n" +
		"█≡  Pass the icon requirement to the planner                      1.2s · ~00.3k█\n"
	closed := iconless(m.View().Content)
	if !strings.Contains(closed, callsTop+line+callsBottom) {
		t.Errorf("closed:\n%s", closed)
	}
	y := clickOn(t, m, now, "Ran 3")
	if got := iconless(m.View().Content); !strings.Contains(got, "\n\n"+callsTop+line+callsParting+calls+callsBottom+"\n done\n") {
		t.Errorf("open:\n%s", got)
	}
	if !strings.Contains(m.snapshot, "≡ Ran 3 commands  1m06s · ~04.4k\n≡ Load the guidelines  12ms") {
		t.Errorf("open, plain:\n%s", m.snapshot)
	}
	checkRow(t, m, "open", "Ran 3", y)
	clickOn(t, m, now, "Run the unit")
	checkRow(t, m, "after a click on a call", "Run the unit", y+3)
	clickOn(t, m, now, "Ran 3")
	if got := iconless(m.View().Content); got != closed {
		t.Errorf("closed again:\n%s\nwas\n%s", got, closed)
	}
}

func TestAnOpenBandsLineIsATitleBarThatKeepsItsRowsAndColours(t *testing.T) {
	m, f, now := clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 3)
	f.text("a1", "done")
	y := clickOn(t, m, now, "Ran 3")
	open := strings.Split(m.view.View(), "\n")
	checkTitledColours(t, "open", open[y-1:y+6], 80, defaultTheme.call)
	clickOn(t, m, now, "Ran 3")
	if closed := strings.Split(m.view.View(), "\n"); !slices.Equal(closed[:y+1], open[:y+1]) {
		t.Errorf("the line's rows are %q closed and %q open", closed[y-1:y+1], open[y-1:y+1])
	}
}

func TestInANarrowWindowAnOpenBandsDetailsStayInItsTitle(t *testing.T) {
	m, f, now := clicking(t, 46, 24)
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two")
	f.text("a1", "meanwhile")
	y := clickOn(t, m, now, "Ran 2")
	want := strings.Repeat("▅", 46) + "\n" +
		"█≡  Ran 2 commands                           █\n" +
		"█   ⠋                                        █\n" +
		strings.Repeat("▄", 46) + "\n" +
		"█≡  One                                      █\n" +
		"█   <00.1k                                   █\n" +
		"█≡  Two                                      █\n" +
		"█   ⠋                                        █\n" +
		strings.Repeat("▀", 46) + "\n"
	if got := iconless(m.View().Content); !strings.Contains(got, want) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	m.spin, _ = m.spin.Update(m.spin.Tick())
	if n := strings.Count(ansi.Strip(m.View().Content), "█   "+workingFrames[1]); n != 2 {
		t.Errorf("%d spinners turn, want the line's and the call's", n)
	}
	*now = now.Add(time.Second)
	press(m, 5, y+1)
	if strings.Contains(m.shown(), "One") {
		t.Errorf("a click on the line's details didn't close it:\n%s", m.shown())
	}
	checkRow(t, m, "closed", "Ran 2", y)
}

func TestOnlyTheClickedBandOpens(t *testing.T) {
	m, f, now := clicking(t, 80, 24)
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 1)
	f.text("a1", "halfway")
	f.call("c3", "Three", 0)
	f.call("c4", "Four", 0)
	f.end("completed")
	clickOn(t, m, now, "Ran 2 commands")
	if want := "you: go\n\n ≡ Ran 2 commands\n ≡ One\n ≡ Two\n\n halfway\n\n ≡ Ran 2 commands\n\n · completed\n"; m.shown() != want {
		t.Errorf("got %q, want %q", m.shown(), want)
	}
	clickOn(t, m, now, "halfway")
	if !strings.Contains(m.shown(), "One") {
		t.Errorf("a click elsewhere closed it:\n%s", m.shown())
	}
}

func TestADragOrAClickThatClearsASelectionOpensNothing(t *testing.T) {
	m, f, now := clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 3)
	f.text("a1", "done")
	x, y := find(t, m, "Ran 3")
	still := func(when string) {
		t.Helper()
		if strings.Contains(m.shown(), "Call 0") {
			t.Errorf("%s opened the band", when)
		}
		*now = now.Add(time.Second)
	}
	drag(t, m, x, y, x+8, y)
	if m.sel.text != "Ran 3 com" {
		t.Errorf("the drag selected %q", m.sel.text)
	}
	still("a drag")
	press(m, x, y)
	if m.sel.active() {
		t.Error("the click didn't clear the selection")
	}
	still("a click that cleared a selection")
	drag(t, m, x+30, y, x+40, y)
	still("a drag over no text")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseRight})
	still("the right button")
	press(m, x, y)
	if !strings.Contains(m.shown(), "Call 0") {
		t.Error("the next click didn't open it")
	}
}

func TestADoubleClickOpensABandAndSelectsAWord(t *testing.T) {
	m, f, _ := clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 3)
	f.text("a1", "done")
	x, y := find(t, m, "commands")
	multiClick(t, m, x, y, 2)
	if m.sel.text != "commands" || !strings.Contains(m.shown(), "Call 0") {
		t.Errorf("selected %q:\n%s", m.sel.text, m.shown())
	}
	checkRow(t, m, "opened", "commands", y)

	m, f, _ = clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 3)
	f.text("a1", "done")
	multiClick(t, m, x+30, y, 2)
	if m.sel.shown() || !strings.Contains(m.shown(), "Call 0") {
		t.Errorf("where there is no word: selected %q:\n%s", m.sel.text, m.shown())
	}
}

func TestOpeningABandWhileFollowingKeepsTheViewUntilEnd(t *testing.T) {
	for _, height := range []int{14, 24} {
		t.Run(fmt.Sprint(height), func(t *testing.T) {
			m, f, now := clicking(t, 80, height)
			f.turn("go")
			numberedCalls(f, 4)
			f.text("a1", "done")
			if !m.atEnd {
				t.Fatal("set up: the view doesn't follow the end")
			}
			y := clickOn(t, m, now, "Ran 4")
			*now = now.Add(time.Second)
			for i := range 6 {
				f.call(fmt.Sprintf("d%d", i), fmt.Sprintf("Later %d", i), 0)
				f.text(fmt.Sprintf("b%d", i), fmt.Sprintf("part %d", i))
				checkRow(t, m, "after new text", "Ran 4", y)
			}
			if got := m.edgeLabel(t); !strings.Contains(got, "more lines · End") {
				t.Errorf("the edge says %q", got)
			}
			m.press("end")
			f.text("c1", "more")
			if !m.atEnd || !strings.Contains(m.view.View(), "more") || m.edgeLabel(t) != "" {
				t.Errorf("End doesn't follow again:\n%s", ansi.Strip(m.view.View()))
			}
		})
	}
}

func TestAfterEndAnOpenBandNoLongerKeepsTheViewFromFollowing(t *testing.T) {
	m, f, now := clicking(t, 80, 14)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", "done")
	clickOn(t, m, now, "Ran 4")
	m.press("end")
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.atEnd || m.edgeLabel(t) == "" {
		t.Fatal("set up: the view is still at the end")
	}
	for height := 15; m.edgeLabel(t) != ""; height++ {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: height})
	}
	f.text("a2", paragraphs("new", 5))
	if !strings.Contains(m.view.View(), "new 5") || m.edgeLabel(t) != "" {
		t.Errorf("new text isn't followed:\n%s", ansi.Strip(m.view.View()))
	}
}

func TestClosingABandAtTheEndFollowsAgain(t *testing.T) {
	m, f, now := clicking(t, 80, 14)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", "done")
	clickOn(t, m, now, "Ran 4")
	clickOn(t, m, now, "Ran 4")
	if !m.atEnd {
		t.Error("the view doesn't follow the end again")
	}
}

func TestAnOpenBandShowsACallThatEndsLate(t *testing.T) {
	m, f, now := clicking(t, 80, 24)
	f.turn("go")
	f.call("c1", "One")
	f.call("c2", "Two")
	f.text("a1", "meanwhile")
	y := clickOn(t, m, now, "Ran 2")
	check := func(want string) {
		t.Helper()
		if !strings.Contains(m.shown(), want) {
			t.Errorf("got\n%s\nwant\n%s", m.shown(), want)
		}
		checkRow(t, m, want, "Ran 2", y)
	}
	check(" ≡ Ran 2 commands ⠋\n ≡ One ⠋\n ≡ Two ⠋\n")
	m.spin, _ = m.spin.Update(m.spin.Tick())
	if n := strings.Count(ansi.Strip(m.View().Content), workingFrames[1]); n != 4 {
		t.Errorf("%d spinners turn, want those of the line, both calls and Working…", n)
	}
	f.add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0}`)
	check(" ≡ Ran 2 commands ⠋\n ≡ One\n ≡ Two ⠋\n")
	f.add("tool-call-completed.v1", `{"toolCallId":"c2","exitCode":1}`)
	check(" ≡ Ran 2 commands\n ≡ One\n ≡ Two\n")
}

func TestAViewInAnOpenBandHoldsOnToItsTopRow(t *testing.T) {
	for _, top := range []string{"Call 0", "Call 5"} {
		m, f, now := clicking(t, 80, 12)
		f.turn("go")
		numberedCalls(f, 12)
		f.text("a1", paragraphs("reply", 8))
		m.scrollTo(0)
		clickOn(t, m, now, "Ran 12")
		*now = now.Add(time.Second)
		_, y := find(t, m, "Call 0")
		if top == "Call 5" {
			y += 5
		}
		m.scrollTo(y)
		checkRow(t, m, "set up", top, 0)
		f.text("a2", "new")
		checkRow(t, m, "after new text", top, 0)
		m.Update(tea.WindowSizeMsg{Width: 50, Height: 12})
		checkRow(t, m, "narrower", top, 0)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 9})
		checkRow(t, m, "wide again and lower", top, 0)
	}
}

func TestABandAboveTheViewStaysOpenWithoutMovingIt(t *testing.T) {
	m, f, now := clicking(t, 80, 12)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", paragraphs("reply", 12))
	m.scrollTo(0)
	clickOn(t, m, now, "Ran 4")
	*now = now.Add(time.Second)
	_, y := find(t, m, "Call 0")
	m.scrollTo(y + 7)
	before := m.topLine()
	f.text("a2", "new")
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	if m.topLine() != before || !strings.Contains(m.shown(), "Call 3") {
		t.Errorf("the top line is %q, was %q", m.topLine(), before)
	}
}

func TestClosingABandWhoseFirstRowIsScrolledOff(t *testing.T) {
	m, f, now := clicking(t, 50, 12)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", paragraphs("reply", 12))
	m.scrollTo(0)
	y := clickOn(t, m, now, "Ran 4")
	m.scrollTo(y + 1)
	if m.topLine() == "" || strings.Contains(m.view.View(), "Ran 4") {
		t.Fatalf("set up: the top line is %q", m.topLine())
	}
	*now = now.Add(time.Second)
	offset := m.view.YOffset()
	press(m, 6, 0)
	if strings.Contains(m.shown(), "Call 0") || m.view.YOffset() != offset {
		t.Errorf("the view is at %d, was %d:\n%s", m.view.YOffset(), offset, m.shown())
	}
}

func TestADoubleClickOnABandsLastVisibleRowLeavesItOpen(t *testing.T) {
	m, f, now := clicking(t, 80, 12)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", paragraphs("reply", 12))
	m.scrollTo(0)
	_, y := find(t, m, "Ran 4")
	m.scrollTo(y + 1)
	*now = now.Add(time.Second)
	multiClick(t, m, 6, 0, 2)
	if !strings.Contains(m.shown(), "Call 0") {
		t.Errorf("it closed again:\n%s", m.shown())
	}
}

func TestAMessageSentAmongTheCallsStaysBelowTheOpenBand(t *testing.T) {
	m, f, now := clicking(t, 80, 24)
	f.turn("go")
	f.call("c1", "One", 0)
	m.enter("lost")
	m.pending[0].err = fmt.Errorf("no answer")
	f.call("c2", "Two", 0)
	f.text("a1", "done")
	clickOn(t, m, now, "Ran 2")
	got := m.shown()
	if !strings.Contains(got, " ≡ Ran 2 commands\n ≡ One\n ≡ Two\n\n") || strings.Index(got, "lost") < strings.Index(got, "Two") {
		t.Errorf("got\n%s", got)
	}
}

func TestACopyOfAnOpenBandHasItsLineAndItsCalls(t *testing.T) {
	m, copied := selecting(t, 80, nil)
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 0)
	f.text("a1", "done")
	x, y := find(t, m, "Ran 2")
	press(m, x, y)
	m.clicks = clicks{}
	dragCopy(t, m, x, y, 79, y+3)
	if want := []string{"Ran 2 commands\nOne\nTwo"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}
