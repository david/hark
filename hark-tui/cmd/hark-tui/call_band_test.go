package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

func timedCall(description string, took time.Duration, tokens int64) *conversation.Item {
	return &conversation.Item{Kind: conversation.BashCall, Description: description, Done: true, Cost: conversation.Cost{Time: took, Tokens: tokens}}
}

// iconless is what a view shows with the plain marks, and without the spaces at the ends of its rows.
func iconless(view string) string {
	marks := strings.NewReplacer(runningGlyph, "⠋", foldedGlyph, "≡")
	rows := strings.Split(marks.Replace(ansi.Strip(view)), "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return strings.Join(rows, "\n")
}

func (f *feeder) at(seconds float64, typ, data string) {
	f.e.add(typ, data)
	last := &f.e.list[len(f.e.list)-1]
	last.RecordedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(seconds * float64(time.Second))).Format(time.RFC3339Nano)
	f.m.events(*last)
}

// threeCalls feeds the calls of the examples, with the second one's exit code, and stops before the third ends.
func threeCalls(f *feeder, exitCode int) (finish func()) {
	ask := func(at float64, id, description string) {
		f.at(at, "tool-call-requested.v1", fmt.Sprintf(`{"toolCallId":%q,"command":"secret","description":%q}`, id, description))
	}
	answer := func(at float64, id string, exitCode, characters int) {
		f.at(at, "tool-call-completed.v1", fmt.Sprintf(`{"toolCallId":%q,"exitCode":%d,"stdout":%q}`, id, exitCode, strings.Repeat("x", characters)))
	}
	f.turn("go")
	ask(0, "c1", "Load the guidelines")
	answer(0.012, "c1", 0, 7015)
	ask(1, "c2", "Run the unit tests")
	answer(66, "c2", exitCode, 1824)
	ask(70, "c3", "Pass the icon requirement to the planner")
	return func() { answer(71.25, "c3", 0, 702) }
}

const (
	callsTop     = "▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅▅\n"
	callsParting = "▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n"
	callsBottom  = "▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n"
)

func TestConsecutiveCallsShareOneBandWithTheirTimesAndTokens(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	check := func(when, want string) {
		t.Helper()
		if got := iconless(m.View().Content); !strings.Contains(got, "\n\n"+callsTop+want+callsBottom+"\n") || strings.Contains(got, "secret") {
			t.Errorf("%s: got\n%s\nwant\n%s", when, got, callsTop+want+callsBottom)
		}
	}
	finish := threeCalls(f, 0)
	const ended = "" +
		"█≡  Load the guidelines                                           12ms · ~03.2k█\n" +
		"█≡  Run the unit tests                                           1m05s · ~00.8k█\n"
	check("running", ended+"█≡  Pass the icon requirement to the planner                                 ⠋ █\n")
	finish()
	check("finished", ended+"█≡  Pass the icon requirement to the planner                      1.2s · ~00.3k█\n")
	f.text("a1", "done")
	check("collapsed", "█≡  Ran 3 commands                                               1m06s · ~04.4k█\n")

	m = testModel(t, &fakeAPI{})
	f = &feeder{m: m}
	threeCalls(f, 1)()
	check("with a non-zero exit", ended+"█≡  Pass the icon requirement to the planner                      1.2s · ~00.3k█\n")
	f.text("a1", "done")
	check("collapsed with a non-zero exit", "█≡  Ran 3 commands                                               1m06s · ~04.4k█\n")
}

func TestInANarrowWindowACallsDetailsHaveTheirOwnRow(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 24})
	f := &feeder{m: m}
	f.turn("go")
	f.at(0, "tool-call-requested.v1", `{"toolCallId":"c1","description":"Load the guidelines"}`)
	f.at(0.012, "tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"`+strings.Repeat("x", 7015)+`"}`)
	f.at(1, "tool-call-requested.v1", `{"toolCallId":"c2","description":"Pass the icon requirement to the planner"}`)
	want := strings.Repeat("▅", 46) + "\n" +
		"█≡  Load the guidelines                      █\n" +
		"█   12ms · ~03.2k                            █\n" +
		"█≡  Pass the icon requirement to the planner █\n" +
		"█   ⠋                                        █\n" +
		strings.Repeat("▀", 46) + "\n"
	if got := iconless(m.View().Content); !strings.Contains(got, want) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	m.spin, _ = m.spin.Update(m.spin.Tick())
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "█   "+workingFrames[1]) {
		t.Errorf("the spinner in a row of its own doesn't turn:\n%s", got)
	}

	it := timedCall("Search the whole source tree for every use of the old name", 1200*time.Millisecond, 340)
	wantRows := []string{
		strings.Repeat("▅", 40),
		"█≡  Search the whole source tree for   █",
		"█   every use of the old name          █",
		"█   1.2s · ~00.3k                      █",
		strings.Repeat("▀", 40),
	}
	if got := strings.Split(iconless(colored.render(it, 40)), "\n"); !slices.Equal(got, wantRows) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantRows, "\n"))
	}
}

func TestACallsDetailsShareItsRowFrom60Columns(t *testing.T) {
	it := timedCall("Load the guidelines", 12*time.Millisecond, 3200)
	for width, want := range map[int][]string{
		59: {
			"█≡  Load the guidelines                                   █",
			"█   12ms · ~03.2k                                         █",
		},
		60: {"█≡  Load the guidelines                       12ms · ~03.2k█"},
	} {
		want = slices.Concat([]string{strings.Repeat("▅", width)}, want, []string{strings.Repeat("▀", width)})
		if got := strings.Split(iconless(colored.render(it, width)), "\n"); !slices.Equal(got, want) {
			t.Errorf("at %d columns: got\n%s\nwant\n%s", width, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

func TestACallsDetailsEndAtTheBandsEdgeInColumns(t *testing.T) {
	const label = "Load the guidelines"
	for _, c := range []struct {
		cost conversation.Cost
		want string
	}{
		{conversation.Cost{Time: 43 * time.Millisecond, Tokens: 705}, "      43ms · ~00.7k"},
		{conversation.Cost{Time: 65 * time.Second, Tokens: 2900}, "     1m05s · ~02.9k"},
		{conversation.Cost{Time: 1200 * time.Millisecond, Tokens: 8}, "      1.2s · <00.1k"},
		{conversation.Cost{Time: 59*time.Minute + 59*time.Second, Tokens: 999_000}, "   59m59s · ~999.0k"},
		{conversation.Cost{Tokens: 8}, "            <00.1k"},
		{conversation.Cost{Time: 100 * time.Hour, Tokens: 8}, "   100h00m · <00.1k"},
		{conversation.Cost{Time: 1200 * time.Millisecond}, "      1.2s         "},
		{conversation.Cost{}, "                   "},
	} {
		it := timedCall(label, c.cost.Time, c.cost.Tokens)
		row := strings.Split(iconless(colored.render(it, 80)), "\n")[1]
		if !strings.HasSuffix(row, c.want+"█") || ansi.StringWidth(row) != 80 {
			t.Errorf("got %q, want it to end %q", row, c.want+"█")
		}
	}
	it := timedCall(strings.Repeat("x", 200), 100000*time.Hour, 1e12)
	for _, row := range strings.Split(colored.render(it, 60), "\n") {
		if ansi.StringWidth(row) != 60 {
			t.Errorf("with details too long for their space, a row is %d wide: %q", ansi.StringWidth(row), row)
		}
	}
}

func TestACallThatNeverGotAResultShowsNoDetailsAndMovesNothing(t *testing.T) {
	for width, spinner := range map[int]string{80: strings.Repeat(" ", 68) + "⠋ █\n", 46: strings.Repeat(" ", 36) + "█\n█   ⠋" + strings.Repeat(" ", 40) + "█\n"} {
		m := testModel(t, &fakeAPI{})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		f := &feeder{m: m}
		f.turn("go")
		f.call("c1", "Sleep")
		running := iconless(strings.Join(m.lines, "\n"))
		call, _, _ := strings.Cut(running, "\n\n ⠋  Working…")
		if !strings.Contains(call, "\n█≡  Sleep"+spinner) {
			t.Errorf("at %d columns, running:\n%s", width, running)
		}
		f.end("interrupted")
		if got, want := iconless(strings.Join(m.lines, "\n")), strings.Replace(call, "⠋", " ", 1); !strings.HasPrefix(got, want+"\n\n") {
			t.Errorf("at %d columns: got\n%s\nwant\n%s", width, got, want)
		}
	}
}

func TestNothingShownMovesWhenCallsAreAddedOrALongerResultArrives(t *testing.T) {
	const long = "Search the whole source tree for every use of the old name in the tests"
	for _, width := range []int{80, 60, 46} {
		m := testModel(t, &fakeAPI{})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		f := &feeder{m: m}
		ask := func(id string) {
			f.at(0, "tool-call-requested.v1", fmt.Sprintf(`{"toolCallId":%q,"description":%q}`, id, long))
		}
		answer := func(id string, at float64, characters int) {
			f.at(at, "tool-call-completed.v1", fmt.Sprintf(`{"toolCallId":%q,"exitCode":0,"stdout":%q}`, id, strings.Repeat("x", characters)))
		}
		shown := func() string {
			call, _, _ := strings.Cut(iconless(strings.Join(m.lines, "\n")), "\n\n ⠋  Working…")
			return strings.TrimSuffix(call, "\n"+strings.Repeat("▀", width))
		}
		f.turn("go")
		ask("c1")
		answer("c1", 0.005, 1)
		first := shown()
		ask("c2")
		both := strings.Replace(shown(), "⠋", " ", 1)
		if !strings.HasPrefix(both, first+"\n") {
			t.Errorf("at %d columns, a call added: got\n%s\nwant it to start\n%s", width, both, first)
		}
		answer("c2", 3599, 300_000)
		after := shown()
		if !strings.HasPrefix(after, first+"\n") || !strings.Contains(after, "59m59s · ~136.4k") {
			t.Errorf("at %d columns, a longer result: got\n%s\nwant it to start\n%s", width, after, first)
		}
		if got := strings.Replace(after[len(first):], "59m59s · ~136.4k", strings.Repeat(" ", 16), 1); got != both[len(first):] {
			t.Errorf("at %d columns, the result moved its call's label: got\n%s\nwant\n%s", width, got, both[len(first):])
		}
	}
}

// checkFill holds every cell of a band's rows to one fill.
func checkFill(t *testing.T, when string, rows []string, fill color.Color) {
	t.Helper()
	screen := cellsOf(rows, 80)
	for y := range rows {
		for x := range 80 {
			cell := screen.CellAt(x, y)
			drawn := cell.Style.Bg
			if x == 0 || x == 79 || y == 0 || y == len(rows)-1 {
				drawn = cell.Style.Fg
			}
			if cell.Width > 0 && !sameColor(drawn, fill) {
				t.Fatalf("%s: cell %d of row %d is %q in %v on %v, want %v", when, x, y, cell.Content, cell.Style.Fg, cell.Style.Bg, fill)
			}
		}
	}
}

func TestOnlyACollapsedBandIsDrawnAsATitle(t *testing.T) {
	c := defaultTheme.call
	run := &conversation.Item{Kind: conversation.BashCall, Folded: 3, Totals: conversation.Totals{Ended: 3}}
	checkFill(t, "collapsed", strings.Split(colored.render(run, 80), "\n"), c.title)
	checkFill(t, "a lone call", strings.Split(colored.render(timedCall("One", time.Second, 5), 80), "\n"), c.fill)
	checkFill(t, "a running call", strings.Split(colored.render(&conversation.Item{Kind: conversation.BashCall}, 80), "\n"), c.fill)
}

func TestACallsRowsFillTheWindowAtAnyWidth(t *testing.T) {
	for _, it := range []*conversation.Item{
		timedCall("Find 日本語 in\ta\x1b[31m red\x1b[0m file\nb\nc\nd", 59*time.Minute+59*time.Second, 9900),
		{Kind: conversation.BashCall, Folded: 12, Totals: conversation.Totals{Ended: 12}},
		{Kind: conversation.BashCall},
	} {
		for width := 3; width <= 130; width++ {
			for i, row := range strings.Split(colored.render(it, width), "\n") {
				if n := ansi.StringWidth(row); n != width || strings.Contains(row, "\x1b[31m") {
					t.Errorf("row %d of %q at %d columns is %d wide: %q", i, it.Description, width, n, row)
				}
			}
		}
	}
}

func TestOnlyACallsLastSpinnerFrameTurns(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "Print "+workingFrames[0])
	m.spin, _ = m.spin.Update(m.spin.Tick())
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Print "+workingFrames[0]) || !strings.Contains(got, "  "+workingFrames[1]+" ") {
		t.Errorf("got\n%s", got)
	}
}

func TestACollapsedRunSpinsUntilItsLastCallEnds(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two")
	f.text("a1", "meanwhile")
	if got := iconless(strings.Join(m.lines, "\n")); !strings.Contains(got, "\n█≡  Ran 2 commands"+strings.Repeat(" ", 59)+"⠋ █\n") {
		t.Errorf("while a call runs:\n%s", got)
	}
	f.add("tool-call-completed.v1", `{"toolCallId":"c2","exitCode":1}`)
	if got := m.shown(); !strings.Contains(got, " ≡ Ran 2 commands\n") {
		t.Errorf("once it ended:\n%s", got)
	}
}

func TestACopyOfCallsLeavesOutTheirDetails(t *testing.T) {
	for _, width := range []int{80, 46} {
		m, copied := selecting(t, width, nil)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		threeCalls(&feeder{m: m}, 0)()
		dragCopy(t, m, 0, 0, width-1, len(m.lines)-1)
		want := []string{"go\n\nLoad the guidelines\nRun the unit tests\nPass the icon requirement to the planner"}
		if !slices.Equal(*copied, want) {
			t.Errorf("at %d columns: copied %q, want %q", width, *copied, want)
		}
	}
}

func TestACallsTokensAreInThousandsWithTwoDigitsBeforeThePoint(t *testing.T) {
	for n, want := range map[int64]string{
		0:           "",
		1:           "<00.1k",
		49:          "<00.1k",
		50:          "~00.1k",
		149:         "~00.1k",
		150:         "~00.2k",
		705:         "~00.7k",
		949:         "~00.9k",
		950:         "~01.0k",
		2_900:       "~02.9k",
		13_249:      "~13.2k",
		99_949:      "~99.9k",
		99_950:      "~100.0k",
		123_400:     "~123.4k",
		999_949:     "~999.9k",
		999_950:     "~01.0M",
		1_249_999:   "~01.2M",
		99_949_999:  "~99.9M",
		99_950_000:  "~100.0M",
		123_400_000: "~123.4M",
	} {
		if _, got := callCost(conversation.Cost{Tokens: n}); got != want {
			t.Errorf("%d: got %q, want %q", n, got, want)
		}
	}
}

func TestACallsTimeHasADecimalUnderTenSeconds(t *testing.T) {
	for took, want := range map[time.Duration]string{
		0:                       "<00.1k",
		12 * time.Millisecond:   "12ms · <00.1k",
		999 * time.Millisecond:  "999ms · <00.1k",
		time.Second:             "1.0s · <00.1k",
		1290 * time.Millisecond: "1.2s · <00.1k",
		9990 * time.Millisecond: "9.9s · <00.1k",
		10 * time.Second:        "10s · <00.1k",
		65 * time.Second:        "1m05s · <00.1k",
	} {
		if got := dotted(callCost(conversation.Cost{Time: took, Tokens: 5})); got != want {
			t.Errorf("%s: got %q, want %q", took, got, want)
		}
	}
}
