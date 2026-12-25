package main

import (
	"errors"
	"fmt"
	"image/color"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
)

func numbered(name string, n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("%s %d.", name, i+1)
	}
	return strings.Join(lines, "\n")
}

// answered is a window with 20 rows of conversation, showing messages that each have a reply of 40 lines.
func answered(t *testing.T, messages ...string) (*model, *[]string) {
	t.Helper()
	m, copied := copying(t, 40)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	if m.view.Height() != 20 {
		t.Fatalf("set up: %d rows of conversation", m.view.Height())
	}
	for i, text := range messages {
		m.events(fromYou(int64(2*i+1), fmt.Sprintf("m%d", i), text), appendedTo(int64(2*i+2), fmt.Sprintf("a%d", i), numbered(fmt.Sprintf("reply %d line", i+1), 40)))
	}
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

// onScreen is the rows of the conversation on screen, without the bands' sides.
func (m *model) onScreen() []string {
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")[:m.view.Height()]
	for i, row := range rows {
		switch {
		case strings.HasPrefix(row, "▅"):
			rows[i] = "▅"
		case strings.HasPrefix(row, "▀"):
			rows[i] = "▀"
		default:
			rows[i] = strings.TrimSpace(inside(row))
		}
	}
	return rows
}

func one(text string) []string { return []string{"▅", bandIcon + "  " + text, "▀"} }

// withoutTime cuts the time a one-row message ends in.
func withoutTime(rows []string) []string {
	out := slices.Clone(rows)
	for i, row := range out {
		if strings.HasPrefix(row, bandIcon) {
			out[i] = strings.TrimSpace(strings.TrimSuffix(row, strings.TrimSpace(stamped)))
		}
	}
	return out
}

func checkTop(t *testing.T, when string, m *model, want ...string) {
	t.Helper()
	rows := withoutTime(m.onScreen())
	if len(rows) < len(want) || !slices.Equal(rows[:len(want)], want) {
		t.Errorf("%s: the top is not %q:\n%s", when, want, strings.Join(rows, "\n"))
	}
}

func TestYourMessageStaysAtTheTopWhileTheReplyGrowsPastTheScreen(t *testing.T) {
	m, _ := answered(t)
	m.events(fromYou(1, "m1", "the question"))
	for i := range 60 {
		m.events(appendedTo(int64(i+2), "a1", fmt.Sprintf("line %d.\n", i+1)))
		checkTop(t, fmt.Sprintf("after %d lines", i+1), m, one("the question")...)
		if rows := m.onScreen(); !slices.Contains(rows, fmt.Sprintf("line %d.", i+1)) {
			t.Fatalf("the newest line isn't shown:\n%s", strings.Join(rows, "\n"))
		}
	}
}

func TestYourMessageSticksWhileItIsSentAndItsSpinnerTurns(t *testing.T) {
	m := testModel(t, &fakeAPI{id: "m1"})
	m.enter("the question")
	m.events(appendedTo(1, "a1", numbered("line", 40)))
	m.Update(m.spin.Tick())
	checkTop(t, "being sent", m, "▅", workingFrames[1]+"  the question", "▀")
}

func TestTheNextMessagePushesTheStuckOneOff(t *testing.T) {
	m, _ := answered(t, "first", "second")
	next := m.starts[2]
	for offset, want := range map[int][]string{
		next - 5: append(one("first"), "reply 1 line 40."),
		next - 4: append(one("first"), "", "▅"),
		next - 3: append(one("first")[1:], "", "▅"),
		next - 2: {"▀", "", "▅"},
		next - 1: append([]string{""}, one("second")...),
		next:     append(one("second"), "", "reply 2 line 1."),
		next + 1: append(one("second"), "reply 2 line 1."),
		next + 2: append(one("second"), "reply 2 line 2."),
		next + 9: append(one("second"), "reply 2 line 9."),
	} {
		m.scrollTo(offset)
		checkTop(t, fmt.Sprintf("%d from the next message", offset-next), m, want...)
	}
}

func TestScrolledBackTheTopShowsTheMessageThatTheRepliesAnswer(t *testing.T) {
	m, _ := answered(t, "question 1", "question 2", "question 3")
	for m.view.YOffset() > 0 {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
		asked := 0
		for _, row := range m.onScreen() {
			var n, line int
			if _, err := fmt.Sscanf(strings.TrimPrefix(row, bandIcon+"  "), "question %d", &n); err == nil {
				asked = n
			}
			if _, err := fmt.Sscanf(row, "reply %d line %d.", &n, &line); err == nil && n != asked && asked != 0 {
				t.Fatalf("reply %d shows below question %d:\n%s", n, asked, strings.Join(m.onScreen(), "\n"))
			}
		}
		if s := m.stuck(); s.gone == 0 && asked == 0 {
			t.Fatalf("at %d, no question shows:\n%s", m.view.YOffset(), strings.Join(m.onScreen(), "\n"))
		}
	}
}

func TestALongMessageShrinksLineByLineAndOpensAgain(t *testing.T) {
	m, _ := answered(t, "before", numbered("ask", 5), "after")
	start := m.starts[2]
	want := [][]string{
		{"▅", "ask 1.", "ask 2.", "ask 3.", "ask 4.", "ask 5.", "", bandIcon, "▀", "", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.", "ask 3.", "ask 4.", "ask 5.", "", "▀", "", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.", "ask 3.", "ask 4.", "ask 5.", "▀", "", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.", "ask 3.", "ask 4.…", "▀", "", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.", "ask 3.…", "▀", "", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.…", "▀", "", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.…", "▀", "reply 2 line 1."},
		{"▅", "ask 1.", "ask 2.…", "▀", "reply 2 line 2."},
	}
	m.scrollTo(start)
	step := func(i int, when string) {
		if got := m.view.YOffset() - start; got != i {
			t.Fatalf("scrolled %d rows, want %d", got, i)
		}
		checkTop(t, fmt.Sprintf("%s, scrolled %d", when, i), m, want[i]...)
	}
	for i := range want {
		step(i, "down")
		m.view.ScrollDown(1)
		m.stale = true
	}
	for i := len(want) - 1; i >= 0; i-- {
		m.view.ScrollUp(1)
		m.stale = true
		step(i, "up")
	}
}

func TestTheEllipsisKeepsTheBandsColoursAndWidth(t *testing.T) {
	for _, text := range []string{"a\nb\nc", "**bold** `code`\n*all of this second row is in italics*\nmore\nand more", strings.Repeat("移動", 60), "a\n\n\nb", strings.Repeat("x", 200)} {
		for _, width := range []int{3, 4, 7, 12, 39, 40} {
			m, _ := answered(t, text)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			m.scrollTo(m.ends[0] + 1)
			s := m.stuck()
			rows := strings.Split(m.View().Content, "\n")[:s.covered()]
			if s.covered() != 4 || !strings.Contains(ansi.Strip(rows[2]), "…") {
				t.Fatalf("%q at %d: got %q", text, width, rows)
			}
			for _, row := range rows {
				if ansi.StringWidth(row) != width {
					t.Errorf("%q at %d: a row is %d wide: %q", text, width, ansi.StringWidth(row), ansi.Strip(row))
				}
			}
			checkColours(t, "stuck", rows, width, defaultTheme.you)
		}
	}
}

func TestAMessageTallerThanTheScreenScrollsPastThenSticks(t *testing.T) {
	m, _ := answered(t, "before", numbered("ask", 50))
	start, end := m.starts[2], m.ends[2]
	seen := map[string]bool{}
	for offset := start; offset <= end+3; offset++ {
		m.scrollTo(offset)
		if end-offset > 4 {
			if m.stuck() != (stuck{}) {
				t.Fatalf("scrolled %d into it, something sticks", offset-start)
			}
			for _, row := range m.onScreen() {
				seen[row] = true
			}
			continue
		}
		checkTop(t, fmt.Sprintf("%d rows past its end", offset-end), m, "▅", "ask 1.", "ask 2.…", "▀")
	}
	for i := range 50 {
		if !seen[fmt.Sprintf("ask %d.", i+1)] {
			t.Errorf("line %d never showed", i+1)
		}
	}
}

func TestOnlyYourOwnSentMessagesStick(t *testing.T) {
	m, _ := answered(t, "the question")
	m.events(
		fromChild(10, "n1", finished("completed")), appendedTo(11, "b1", numbered("one", 30)),
		fromSession(12, "n2", "another session"), appendedTo(13, "b2", numbered("two", 30)),
		client.Event{Position: 14, Type: "message-received.v1", Data: []byte(`{"messageId":"n3","from":"schedule:daily:check-passed","text":"go"}`)}, appendedTo(15, "b3", numbered("three", 30)))
	m.enter("never sent")
	m.Update(sentMsg{send: m.pending[0], err: errors.New("boom")})
	m.events(appendedTo(16, "b4", numbered("four", 30)))
	for offset := m.starts[1]; offset <= m.view.TotalLineCount()-m.view.Height(); offset++ {
		m.scrollTo(offset)
		checkTop(t, fmt.Sprintf("at %d", offset), m, one("the question")...)
	}
}

// Whatever the lengths, paging shows every row of text, both ways, and gets to the ends.
func TestPagingPastStuckMessagesSkipsNothing(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	for range 150 {
		m, _ := copying(t, 40)
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 14 + random.IntN(20)})
		want := map[string]bool{}
		for i := range 6 {
			ask, reply := numbered(fmt.Sprintf("ask %d", i), 1+random.IntN(12)), numbered(fmt.Sprintf("say %d", i), 1+random.IntN(50))
			if random.IntN(5) == 0 {
				ask = numbered(fmt.Sprintf("ask %d", i), 40)
			}
			m.events(fromYou(int64(2*i+1), fmt.Sprintf("m%d", i), ask), appendedTo(int64(2*i+2), fmt.Sprintf("a%d", i), reply))
			for _, line := range strings.Split(ask+"\n"+reply, "\n") {
				want[line] = true
			}
		}
		for _, key := range []string{"pgup", "pgdown"} {
			seen := map[string]bool{}
			for range 200 {
				for _, row := range withoutTime(m.onScreen()) {
					row = strings.TrimPrefix(row, bandIcon+"  ")
					seen[strings.TrimSuffix(row, "…")] = true
				}
				was := m.view.YOffset()
				m.press(key)
				if m.view.YOffset() == was {
					break
				}
			}
			if key == "pgup" && m.view.YOffset() != 0 || key == "pgdown" && !m.view.AtBottom() {
				t.Fatalf("%s stopped at %d of %d", key, m.view.YOffset(), len(m.lines))
			}
			for line := range want {
				if !seen[line] {
					t.Fatalf("%s in %d rows skipped %q", key, m.view.Height(), line)
				}
			}
		}
	}
}

func TestADragBelowAStuckMessageCopiesExactlyWhatItCovers(t *testing.T) {
	m, copied := answered(t, numbered("ask", 5))
	m.scrollTo(m.ends[0] + 10)
	checkTop(t, "set up", m, "▅", "ask 1.", "ask 2.…", "▀", "reply 1 line 14.", "reply 1 line 15.")
	dragCopy(t, m, 1, 4, 39, 5)
	got := dragCopy(t, m, 9, 5, 14, 5)
	if want := []string{"reply 1 line 14.\nreply 1 line 15.", "line 1"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
	if !slices.Equal(got, []string{"line 1"}) {
		t.Errorf("highlighted %q", got)
	}
}

func TestADragOnAStuckMessageCopiesFromItAlone(t *testing.T) {
	for name, c := range map[string]struct {
		x0, y0, x1, y1 int
		want           string
	}{
		"its words":           {5, 1, 6, 1, "1."},
		"both rows":           {0, 1, 39, 2, "ask 1.\nask 2."},
		"edge to edge":        {0, 0, 39, 3, "ask 1.\nask 2."},
		"up from its edge":    {39, 3, 0, 1, "ask 1.\nask 2."},
		"on into the reply":   {0, 2, 12, 9, "ask 2."},
		"on below the window": {0, 2, 12, 30, "ask 2."},
	} {
		m, copied := answered(t, numbered("ask", 5))
		m.scrollTo(m.ends[0] + 10)
		offset := m.view.YOffset()
		drag(t, m, c.x0, c.y0, c.x1, c.y1)
		if !strings.Contains(m.View().Content, "\x1b[7m") {
			t.Errorf("%s: the selection isn't highlighted on screen", name)
		}
		copySelected(t, m)
		if !slices.Equal(*copied, []string{c.want}) || m.view.YOffset() != offset {
			t.Errorf("%s: copied %q, want %q; scrolled %d", name, *copied, c.want, m.view.YOffset()-offset)
		}
	}
	m, copied := answered(t, numbered("ask", 5))
	m.scrollTo(m.ends[0] + 10)
	clickCopy(t, m, 1, 1, 2)
	if want := []string{"ask"}; !slices.Equal(*copied, want) {
		t.Errorf("a double-click copied %q, want %q", *copied, want)
	}
}

func TestADragOnAStuckMessageStaysOnItWhateverSticksLater(t *testing.T) {
	m, copied := answered(t, "before", numbered("ask", 5), "after")
	hold := func() {
		m.scrollTo(m.ends[2] + 5)
		m.Update(tea.MouseClickMsg{X: 1, Y: 1, Button: tea.MouseLeft})
		m.Update(tea.MouseMotionMsg{X: 5, Y: 2, Button: tea.MouseLeft})
	}
	wheel := func(button tea.MouseButton, until func() bool) {
		for range 100 {
			if until() {
				return
			}
			m.Update(tea.MouseWheelMsg{Button: button})
		}
		t.Fatal("set up: it never scrolled there")
	}
	stuckOn := func(part int) func() bool {
		return func() bool { s := m.stuck(); return s.height > 0 && s.gone == 0 && s.part == part }
	}

	hold()
	wheel(tea.MouseWheelDown, stuckOn(4))
	m.Update(tea.MouseMotionMsg{X: 9, Y: 12, Button: tea.MouseLeft})
	letGo(m)
	copySelected(t, m)
	hold()
	wheel(tea.MouseWheelUp, stuckOn(0))
	wheel(tea.MouseWheelUp, func() bool { return m.view.YOffset()+m.view.Height() <= m.starts[2] })
	_, cmd := m.Update(tea.MouseMotionMsg{X: 9, Y: 0, Button: tea.MouseLeft})
	if cmd != nil {
		t.Error("it scrolls at the top edge")
	}
	letGo(m)
	copySelected(t, m)
	// Pushed off, the message moves up under the mouse, to its end. Scrolled up to, it opens below the mouse, which is
	// then before its start.
	if want := []string{"ask 1.\nask 2.", "a"}; !slices.Equal(*copied, want) {
		t.Errorf("with another stuck, copied %q, want %q", *copied, want)
	}

	*copied = nil
	hold()
	wheel(tea.MouseWheelUp, func() bool { return m.view.YOffset() < m.starts[2]-5 })
	m.Update(tea.MouseMotionMsg{X: 9, Y: 19, Button: tea.MouseLeft})
	letGo(m)
	copySelected(t, m)
	if want := []string{numbered("ask", 5)}; !slices.Equal(*copied, want) {
		t.Errorf("opened and dragged past its end, copied %q, want %q", *copied, want)
	}
}

func TestADragUpOntoAStuckMessageScrollsAndCopiesOnlyTheReply(t *testing.T) {
	m, copied := answered(t, numbered("ask", 5))
	m.scrollTo(m.ends[0] + 20)
	checkTop(t, "set up", m, "▅", "ask 1.", "ask 2.…", "▀", "reply 1 line 24.")
	offset := m.view.YOffset()
	m.Update(tea.MouseClickMsg{X: 16, Y: 6, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseMotionMsg{X: 1, Y: 4, Button: tea.MouseLeft})
	if cmd != nil || m.view.YOffset() != offset {
		t.Errorf("the first row below it scrolls by %d", offset-m.view.YOffset())
	}
	_, cmd = m.Update(tea.MouseMotionMsg{X: 1, Y: 2, Button: tea.MouseLeft})
	if cmd == nil || m.view.YOffset() != offset-1 {
		t.Fatalf("on the message, it scrolled %d rows, want 1", offset-m.view.YOffset())
	}
	m.Update(dragTick(m.dragTicks))
	if text := m.sel.text; strings.Contains(text, "ask") || !strings.HasPrefix(text, "reply 1 line 22.") {
		t.Errorf("held on the message, it selects %q", text)
	}
	m.Update(tea.MouseMotionMsg{X: 1, Y: 4, Button: tea.MouseLeft})
	letGo(m)
	copySelected(t, m)
	if want := []string{"reply 1 line 22.\nreply 1 line 23.\nreply 1 line 24.\nreply 1 line 25.\nreply 1 line 26."}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestADragFromYourMessageThatThenSticksKeepsAllItSelected(t *testing.T) {
	m, copied := answered(t, "the question")
	m.scrollTo(0)
	m.Update(tea.MouseClickMsg{X: 4, Y: 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 39, Y: 20, Button: tea.MouseLeft})
	for range 8 {
		m.Update(dragTick(m.dragTicks))
	}
	if m.stuck().covered() == 0 {
		t.Fatal("set up: it doesn't stick")
	}
	letGo(m)
	copySelected(t, m)
	if len(*copied) != 1 || !strings.HasPrefix((*copied)[0], "the question\n\nreply 1 line 1.\nreply 1 line 2.") || !strings.Contains((*copied)[0], "line 24.") {
		t.Errorf("copied %q", *copied)
	}
}

func TestInAShortWindowNothingSticks(t *testing.T) {
	m, _ := answered(t, "the question")
	for _, c := range []struct {
		height int
		sticks bool
	}{{24, true}, {16, true}, {15, false}, {10, false}, {4, false}, {24, true}} {
		m.Update(tea.WindowSizeMsg{Width: 40, Height: c.height})
		if got := strings.Contains(strings.Join(m.onScreen(), "\n"), "the question"); got != c.sticks {
			t.Errorf("at %d rows, %d of them the conversation's, it sticks: %v, want %v", c.height, m.view.Height(), got, c.sticks)
		}
	}
}

func TestAResizeKeepsTheFirstRowBelowAStuckMessage(t *testing.T) {
	m, _ := answered(t, numbered("ask", 5), "next")
	m.scrollTo(m.ends[0] + 10)
	for _, width := range []int{30, 80, 20, 40} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		checkTop(t, fmt.Sprintf("at %d", width), m, "▅", "ask 1.", "ask 2.…", "▀", "reply 1 line 14.")
	}
}

func TestNewTextBelowAStuckMessageMovesNothing(t *testing.T) {
	m, _ := answered(t, "the question", numbered("ask", 5))
	m.events(appendedTo(5, "a1", "\n\nmore"))
	for _, offset := range []int{m.starts[2] - 4, m.ends[2] - 6, m.ends[2] - 4, m.ends[2] + 7} {
		m.scrollTo(offset)
		before := m.onScreen()
		if s := m.stuck(); s.covered() == 0 || (offset != m.ends[2]+7) != (before[s.covered()] == "") {
			t.Fatalf("set up: at %d, below what sticks is %q", offset, before[s.covered()])
		}
		m.events(appendedTo(int64(100+offset), "a1", " and more"))
		if after := m.onScreen(); m.view.YOffset() != offset || !slices.Equal(after, before) {
			t.Errorf("new text moved the view from %d to %d:\n%s", offset, m.view.YOffset(), strings.Join(after, "\n"))
		}
	}
}

func TestPicturesAreCutOffAtAStuckMessage(t *testing.T) {
	mine, theirs := picture(t, 300, 300, color.White), picture(t, 300, 300, color.Black)
	api := stored(mine, theirs)
	m := testModel(t, api)
	other := sentPictures(3, "m2", "look too", theirs)
	other.Data = []byte(strings.Replace(string(other.Data), `"from":"user"`, `"from":"session:abc"`, 1))
	m.events(sentPictures(1, "m1", "look", mine), appendedTo(2, "a1", numbered("line", 10)), other, appendedTo(4, "a2", numbered("more", 40)))
	if len(m.placed) != 2 {
		t.Fatalf("set up: %d pictures", len(m.placed))
	}
	for offset := 0; offset < m.starts[3]; offset++ {
		m.scrollTo(offset)
		m.fetch()
		m.load()
		covered := m.stuck().covered()
		visible := map[string]int{}
		for _, im := range m.View().Images {
			for y := im.Y; y < im.Y+im.Height; y++ {
				if y >= im.Clip.Min.Y && y < im.Clip.Max.Y {
					visible[im.Key]++
					if im.Key == imageID(theirs) && y < covered {
						t.Fatalf("at %d, a picture shows over the stuck message, in row %d of %d", offset, y, covered)
					}
					if im.Key == imageID(mine) && covered > 0 && y >= covered-1 {
						t.Fatalf("at %d, the message's own picture leaves its box, in row %d of %d", offset, y, covered)
					}
				}
			}
		}
		// Its picture begins 3 rows down, and is cut from the bottom as the box shrinks.
		if want := min(4, max(0, m.ends[0]-offset-1-3)); visible[imageID(mine)] != want {
			t.Errorf("at %d, %d rows of the message's picture show, want %d", offset, visible[imageID(mine)], want)
		}
	}
}

func TestASpinnerBehindAStuckMessageDoesntTurnInIt(t *testing.T) {
	m, _ := answered(t)
	m.events(fromYou(1, "m1", workingFrames[0]+" one\n"+workingFrames[0]+" two\nthree"))
	e := &events{position: 1}
	e.add("turn-started.v1", `{"messageIds":["m1"]}`).add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Wait"}`)
	for i := range 6 {
		e.add("tool-call-requested.v1", fmt.Sprintf(`{"toolCallId":"d%d","description":%q}`, i, numbered("call", 3)))
	}
	m.events(e.list...)
	m.Update(m.spin.Tick())
	for offset := range m.view.TotalLineCount() - m.view.Height() + 1 {
		m.scrollTo(offset)
		if rows := strings.Join(m.onScreen()[:3], "\n"); !strings.Contains(rows, workingFrames[0]+" one") {
			t.Errorf("at %d, the message's text turned:\n%s", offset, rows)
		}
	}
}

// Whether it is in the message that sticks or in the reply below it, selected text holds still on the screen, and is
// what c copies and q quotes, whatever arrives.
func TestSelectedTextHoldsStillWithAMessageAtTheTop(t *testing.T) {
	for name, c := range map[string]struct {
		text, want string
		clicks     int
		scrolled   bool
	}{
		"a word of the message":              {"ask", "ask", 2, false},
		"the message's second row":           {"ask 2.", "ask 2.", 1, false},
		"a line of the reply":                {"reply 1 line 38.", "reply 1 line 38.", 1, false},
		"the message, scrolled back":         {"ask 2.", "ask 2.", 1, true},
		"the reply right below, scrolled up": {"reply 1 line 14.", "reply 1 line 14.", 1, true},
	} {
		for _, key := range []string{"c", "q"} {
			when := fmt.Sprintf("%s, %s", name, key)
			m, copied := answered(t, numbered("ask", 5))
			f := &feeder{m: m, e: events{position: 2}}
			f.add("turn-started.v1", `{"messageIds":["m0"]}`)
			if c.scrolled {
				m.scrollTo(m.ends[0] + 10)
			}
			x, y := findOnScreen(t, m, c.text)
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

			_, cmd := m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
			perform(t, m, cmd)
			if key == "c" && !slices.Equal(*copied, []string{c.want}) || key == "q" && m.input.Value() != "> "+c.want+"\n\n" {
				t.Errorf("%s: copied %q, and the input holds %q", when, *copied, m.input.Value())
			}
			if len(highlighted(m)) != 0 || m.atEnd == c.scrolled || c.scrolled && m.view.YOffset() != offset {
				t.Errorf("%s: cleared, highlighted %q, at the end: %v, scrolled %d", when, highlighted(m), m.atEnd, m.view.YOffset()-offset)
			}
			if !c.scrolled {
				checkTop(t, when+", back at the end", m, "▅", "the next question", "▀")
			}
		}
	}
}

// findOnScreen is where a text shows, also in what sticks.
func findOnScreen(t *testing.T, m *model, text string) (x, y int) {
	t.Helper()
	for y, row := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if i := strings.Index(row, text); i >= 0 {
			return ansi.StringWidth(row[:i]), y
		}
	}
	t.Fatalf("no %q on the screen", text)
	return 0, 0
}

func TestEscGoesBackToTheEndFromAStuckMessage(t *testing.T) {
	m, _ := answered(t, "the question")
	multiClick(t, m, 5, 1, 2)
	checkMenu(t, m, "selected", true)
	m.events(appendedTo(3, "a0", "\n"+numbered("more", 30)))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	checkMenu(t, m, "Esc", false)
	if rows := m.onScreen(); !m.view.AtBottom() || !slices.Contains(rows, "more 30.") {
		t.Errorf("not back at the end:\n%s", strings.Join(rows, "\n"))
	}
}
