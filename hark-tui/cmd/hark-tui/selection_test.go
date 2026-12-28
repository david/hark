package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func perform(t *testing.T, m *model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			perform(t, m, c)
		}
	case nil:
	default:
		_, next := m.Update(msg)
		if _, ok := msg.(copiedMsg); !ok {
			perform(t, m, next)
		}
	}
}

func drag(t *testing.T, m *model, x0, y0, x1, y1 int) {
	t.Helper()
	m.Update(tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	perform(t, m, cmd)
}

// copySelected presses c, which copies what is selected.
func copySelected(t *testing.T, m *model) {
	t.Helper()
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	perform(t, m, cmd)
}

// dragCopy selects by dragging and copies it. It returns what was highlighted.
func dragCopy(t *testing.T, m *model, x0, y0, x1, y1 int) []string {
	t.Helper()
	drag(t, m, x0, y0, x1, y1)
	selected := highlighted(m)
	copySelected(t, m)
	return selected
}

// copies is what a drag over the text puts on the clipboard: nothing when there is no text.
func copies(text string) []string {
	if text == "" {
		return nil
	}
	return []string{text}
}

func TestDraggingSelectsTextHighlightsItAndCCopiesIt(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	m.events(received(1, "m1", "alpha beta"), received(2, "m2", "gamma delta"))
	drag(t, m, 1, 1, 8, 5)
	view := m.view.View()
	if !strings.Contains(view, "\x1b[7m") || !strings.Contains(ansi.Strip(view), "alpha beta") {
		t.Errorf("the selection isn't highlighted, or the text changed:\n%q", view)
	}
	copySelected(t, m)
	if want := []string{"alpha beta\n\ngamma"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
	if !strings.Contains(m.snapshot, "\nstatus: copied") {
		t.Errorf("no notice:\n%s", m.snapshot)
	}
	drag(t, m, 1, 1, 8, 5)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if strings.Contains(m.view.View(), "\x1b[7m") {
		t.Error("Esc didn't clear the selection")
	}
	m.Update(tea.MouseClickMsg{X: 3, Y: 0, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseReleaseMsg{X: 3, Y: 0, Button: tea.MouseLeft})
	if cmd != nil || len(copied) != 1 {
		t.Errorf("a click without a drag copied something: %q", copied)
	}
}

func TestACopyTheLocalToolRefusesSaysSo(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.copier = func(string) error { return errors.New("boom") }
	m.events(received(1, "m1", "alpha beta"))
	dragCopy(t, m, 0, 1, 8, 1)
	if !strings.Contains(m.snapshot, "\nstatus: copied with OSC 52 only: boom") {
		t.Errorf("got:\n%s", m.snapshot)
	}
}

func TestTheLocalClipboardToolFollowsTheDisplay(t *testing.T) {
	for _, test := range []struct {
		env   map[string]string
		tools []string
		want  []string
	}{
		{map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"wl-copy", "xclip"}, []string{"/bin/wl-copy"}},
		{map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"xclip"}, []string{"/bin/xclip", "-selection", "clipboard"}},
		{map[string]string{"DISPLAY": ":0"}, []string{"wl-copy"}, nil},
		{map[string]string{}, []string{"wl-copy", "xclip"}, nil},
	} {
		lookPath := func(name string) (string, error) {
			if slices.Contains(test.tools, name) {
				return "/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
		if got := clipboardCommand(func(name string) string { return test.env[name] }, lookPath); !slices.Equal(got, test.want) {
			t.Errorf("%v with %v: got %q, want %q", test.env, test.tools, got, test.want)
		}
	}
}

func TestDraggingToAnEdgeScrollsAndKeepsScrollingWhileHeldThere(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m.messages(1, 20)
	bottom := m.view.YOffset()
	m.Update(tea.MouseClickMsg{X: 0, Y: 3, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseMotionMsg{X: 2, Y: 0, Button: tea.MouseLeft})
	if m.view.YOffset() != bottom-1 || cmd == nil {
		t.Fatalf("dragging to the top row: offset %d, want %d, and a tick", m.view.YOffset(), bottom-1)
	}
	_, cmd = m.Update(cmd())
	if m.view.YOffset() != bottom-2 || cmd == nil {
		t.Fatalf("held at the top row: offset %d, want %d, and another tick", m.view.YOffset(), bottom-2)
	}
	m.Update(tea.MouseMotionMsg{X: 2, Y: 3, Button: tea.MouseLeft})
	if _, next := m.Update(cmd()); m.view.YOffset() != bottom-2 || next != nil {
		t.Errorf("moved away from the edge, it still scrolls: offset %d", m.view.YOffset())
	}

	_, cmd = m.Update(tea.MouseMotionMsg{X: 2, Y: m.view.Height(), Button: tea.MouseLeft})
	if m.view.YOffset() != bottom-1 || cmd == nil {
		t.Fatalf("dragging below the view: offset %d, want %d, and a tick", m.view.YOffset(), bottom-1)
	}
	m.Update(tea.MouseReleaseMsg{X: 2, Y: m.view.Height(), Button: tea.MouseLeft})
	offset := m.view.YOffset()
	if _, next := m.Update(cmd()); m.view.YOffset() != offset || next != nil {
		t.Errorf("released, it still scrolls: offset %d, was %d", m.view.YOffset(), offset)
	}
}

func TestACopyDropsARepliesMarginAndACodeBlocksIndent(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	m.events(received(1, "m1", "hello"), appended(2, "Run **this**, then that:\n\n```\necho hi\n  indented\n```\n\n    four spaces\n\n- item"))
	dragCopy(t, m, 0, 0, 30, 11)
	dragCopy(t, m, 5, 4, 30, 7)
	want := []string{
		"hello\n\nRun this, then that:\n\necho hi\n  indented\n\nfour spaces\n\n· item",
		"this, then that:\n\necho hi\n  indented",
	}
	if !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func TestASelectionAtTheTopRowsOfAScrolledViewCopiesWhatItCovers(t *testing.T) {
	m, copied := answered(t, numbered("ask", 5))
	m.scrollTo(m.ends[0] + 10)
	x, y := find(t, m, "reply ")
	if y != 0 {
		t.Fatalf("set up: the reply begins in row %d", y)
	}
	var top int
	if _, err := fmt.Sscanf(strings.Split(ansi.Strip(m.view.View()), "\n")[0][x:], "reply %d.", &top); err != nil {
		t.Fatal(err)
	}
	line := func(n int) string { return fmt.Sprintf("reply %d.", top+n) }

	drag(t, m, x, 1, x+len(line(2))-1, 2)
	copySelected(t, m)
	multiClick(t, m, x, 0, 2)
	copySelected(t, m)
	if want := []string{line(1) + "\n" + line(2), "reply"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}

	*copied = nil
	offset := m.view.YOffset()
	m.clicks = clicks{}
	m.Update(tea.MouseClickMsg{X: x + len(line(2)), Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x, Y: 0, Button: tea.MouseLeft})
	m.Update(dragTick(m.dragTicks))
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x, Y: 0, Button: tea.MouseLeft})
	perform(t, m, cmd)
	if got := offset - m.view.YOffset(); got != 2 {
		t.Fatalf("held at the top, it scrolled %d rows, want 2", got)
	}
	copySelected(t, m)
	want := []string{fmt.Sprintf("reply %d.\nreply %d.\n%s\n%s\n%s", top-2, top-1, line(0), line(1), line(2))}
	if !slices.Equal(*copied, want) {
		t.Errorf("dragged past the top, copied %q, want %q", *copied, want)
	}
}
