package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	client "github.com/david/hark/hark-client"
)

// hovering gives a model messages as Bubble Tea would, and collects the pointer shapes that it writes.
type hovering struct {
	t       *testing.T
	m       *model
	written []pointerShape
}

func (s *hovering) send(msg tea.Msg) {
	s.t.Helper()
	_, cmd := s.m.Update(msg)
	s.run(cmd)
}

func (s *hovering) run(cmd tea.Cmd) {
	s.t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			s.run(c)
		}
	case tea.RawMsg:
		if shape, ok := msg.Msg.(pointerShape); ok {
			s.written = append(s.written, shape)
			s.send(msg)
		}
	}
}

func (s *hovering) hover(x, y int) { s.t.Helper(); s.send(tea.MouseMotionMsg{X: x, Y: y}) }

// check holds what was written since the last check to one change to a shape, or to none for "".
func (s *hovering) check(when string, want pointerShape) {
	s.t.Helper()
	got := ""
	for _, shape := range s.written {
		got += string(shape)
	}
	if got != string(want) {
		s.t.Errorf("%s: wrote %q, want %q", when, got, want)
	}
	s.written = nil
}

// pointing is a session with a folded run of 4 calls at row y, and the pointer on it, already a hand.
func pointing(t *testing.T, height int) (s *hovering, f *feeder, now *time.Time, y int) {
	t.Helper()
	m, f, now := clicking(t, 80, height)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", "done")
	_, y = find(t, m, "Ran 4")
	s = &hovering{t: t, m: m}
	s.hover(6, y)
	s.check("over the run", handPointer)
	return s, f, now, y
}

// event cancels the stream first, whose next events its command would wait for.
func (s *hovering) event(typ, data string) {
	s.t.Helper()
	s.m.cancel()
	e := events{position: s.m.conv.Last()}
	e.add(typ, data)
	s.send(streamMsg{events: []client.Event{e.list[0]}})
}

func (s *hovering) click(x, y int) {
	s.t.Helper()
	s.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	s.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func TestThePointerIsAHandOnlyOverWhatAClickOpensOrCloses(t *testing.T) {
	s, _, _, y := pointing(t, 24)
	s.hover(79, y-1)
	s.hover(0, y+1)
	s.hover(40, y)
	s.check("elsewhere on the collapsed band, its edges too", "")
	for _, off := range []int{y - 2, y + 2, y + 3, s.m.view.Height(), 23} {
		s.hover(6, off)
		s.check("off the band", normalPointer)
		s.hover(6, off)
		s.check("still off the band", "")
		s.hover(6, y)
		s.check("back on it", handPointer)
	}
	s.click(6, y)
	s.check("opened under the pointer", "")
	s.hover(6, y+2)
	s.check("over the first call", normalPointer)
	s.hover(6, y)
	s.check("over the open run's line", handPointer)
}

func TestThePointerIsNormalOverTheInputWhateverIsScrolledBehindIt(t *testing.T) {
	m, f, _ := clicking(t, 80, 12)
	m.messages(1, 6)
	f.e.position = 6
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", paragraphs("reply", 9))
	run := slices.IndexFunc(m.lines, func(line string) bool { return strings.Contains(line, "Ran 4") })
	m.scrollTo(run - m.view.Height() - 1)
	s := &hovering{t: t, m: m}
	s.hover(6, m.view.Height()+1)
	s.check("over the input", "")
	s.hover(6, m.view.Height()+1)
	if m.runAt(run) == nil || m.view.YOffset()+m.view.Height()+1 != run {
		t.Error("set up: the run isn't behind the input")
	}
}

func TestThePointerIsNormalOverCallsWithoutALine(t *testing.T) {
	m, f, _ := clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 3)
	s := &hovering{t: t, m: m}
	_, y := find(t, m, "Call 1")
	s.hover(6, y)
	s.check("over a call that isn't in a folded run", "")
}

func TestThePointerChangesWithWhatIsUnderIt(t *testing.T) {
	s, _, now, y := pointing(t, 24)
	s.event("assistant-text-appended.v1", `{"messageId":"a1","text":"`+paragraphs("reply", 9)+`"}`)
	s.check("new text pushed the band away", normalPointer)

	s, _, _, _ = pointing(t, 12)
	s.m.scrollTo(0)
	s.send(nil)
	s.written = nil
	_, y = find(t, s.m, "Ran 4")
	s.hover(6, y)
	s.written = nil
	s.send(tea.MouseWheelMsg{X: 6, Y: y, Button: tea.MouseWheelDown})
	s.check("scrolled away", normalPointer)
	s.send(tea.MouseWheelMsg{X: 6, Y: y, Button: tea.MouseWheelUp})
	s.check("scrolled back", handPointer)

	s, _, now, y = pointing(t, 24)
	s.hover(6, y+1)
	s.click(6, y+1)
	s.check("opened by its lower edge, now what parts the line from the calls", "")
	*now = now.Add(time.Second)
	s.click(6, y)
	s.hover(6, y+1)
	s.check("closed", "")

	s, _, _, y = pointing(t, 24)
	s.send(tea.WindowSizeMsg{Width: 80, Height: y + 3})
	s.check("a window too low for the band's row", normalPointer)

	m, f, _ := clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 2)
	s = &hovering{t: t, m: m}
	_, y = find(t, m, "Call 0")
	s.hover(6, y)
	s.check("over a call", "")
	s.event("assistant-text-appended.v1", `{"messageId":"a1","text":"done"}`)
	s.check("the calls folded under it", handPointer)
}

func TestThePointerIsNormalWhileTextIsSelected(t *testing.T) {
	s, _, now, y := pointing(t, 24)
	s.send(tea.MouseClickMsg{X: 6, Y: y, Button: tea.MouseLeft})
	s.check("the button is down", "")
	s.send(tea.MouseMotionMsg{X: 12, Y: y, Button: tea.MouseLeft})
	s.check("a drag starts", normalPointer)
	s.send(tea.MouseMotionMsg{X: 14, Y: y, Button: tea.MouseLeft})
	s.send(tea.MouseReleaseMsg{X: 14, Y: y, Button: tea.MouseLeft})
	s.hover(15, y)
	s.check("text is selected, which a click clears", "")
	*now = now.Add(time.Second)
	s.click(15, y)
	s.check("cleared", handPointer)
}

func TestMovingThePointerNeitherRedrawsNorSelects(t *testing.T) {
	s, _, _, y := pointing(t, 24)
	m := s.m
	m.View()
	clicks := m.clicks
	for x := range 80 {
		s.hover(x, y+2)
		s.hover(x, y)
		if m.stale || m.sel.active() || m.clicks != clicks {
			t.Fatalf("at %d: redrawn %v, selecting %v, clicks %v", x, m.stale, m.sel.active(), m.clicks)
		}
	}
	s.send(tea.MouseClickMsg{X: 6, Y: y, Button: tea.MouseLeft})
	s.hover(20, y)
	if m.sel.shown() {
		t.Errorf("moving after a release that was lost selected %q", m.sel.text)
	}
}

func TestAPointerShapeWaitsForTheOneBefore(t *testing.T) {
	m, f, _ := clicking(t, 80, 24)
	f.turn("go")
	numberedCalls(f, 4)
	f.text("a1", "done")
	_, y := find(t, m, "Ran 4")
	_, first := m.Update(tea.MouseMotionMsg{X: 6, Y: y})
	if _, second := m.Update(tea.MouseMotionMsg{X: 6, Y: 23}); first == nil || second != nil {
		t.Fatalf("first %v, and before it was written %v", first != nil, second != nil)
	}
	_, next := m.Update(first())
	if next == nil || next() != (tea.RawMsg{Msg: normalPointer}) {
		t.Error("the shape it needs by now isn't written next")
	}
}

func TestLeavingTheAlternateScreenResetsItsPointerFirst(t *testing.T) {
	path := t.TempDir() + "/out"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out := terminalOutput{file}
	for _, text := range []string{"drawn", "last" + ansi.ResetModeAltScreenSaveCursor + "after"} {
		if n, err := out.Write([]byte(text)); n != len(text) || err != nil {
			t.Errorf("%q: wrote %d, %v", text, n, err)
		}
	}
	want := "drawnlast" + string(normalPointer) + ansi.ResetModeAltScreenSaveCursor + "after"
	if got := readFile(t, path); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func (p *terminalTUI) checkPointerReset(t *testing.T) {
	t.Helper()
	p.waitFor("keeps running; reattach with")
	p.mu.Lock()
	defer p.mu.Unlock()
	output := p.output.String()
	alternate, main, left := strings.Cut(output, ansi.ResetModeAltScreenSaveCursor)
	last := func(text string) string {
		i := strings.LastIndex(text, "\x1b]22;")
		if i < 0 {
			return ""
		}
		shape, _, _ := strings.Cut(text[i:], "\\")
		return shape + "\\"
	}
	if !left || last(alternate) != string(normalPointer) || last(main) != string(normalPointer) {
		t.Errorf("left %v, the last shapes are %q and %q, want both reset", left, last(alternate), last(main))
	}
}
