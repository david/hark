package main

import (
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const exampleEntries = `
[[selection_menu]]
key = "w"
insert = "wdym?"
quote = true

[[selection_menu]]
key = "y"
insert = "yes"
quote = true

[[selection_menu]]
key = "x"
insert = "go on"
`

// configure gives m the menu entries of a tui.toml.
func configure(t *testing.T, m *model, content string) {
	t.Helper()
	env, _ := writeConfig(t, content)
	cfg, err := loadConfig(getenv(env))
	if err != nil {
		t.Fatal(err)
	}
	m.configured = cfg.menuItems()
}

func TestTheConfiguredEntriesFollowCopyAndQuote(t *testing.T) {
	m, _ := selecting(t, 80, nil)
	configure(t, m, exampleEntries)
	m.events(appended(1, "one two"))
	multiClick(t, m, 2, 0, 2)
	if got, want := m.statusText(), "[c]opy · [q]uote · [w]dym? · [y]es · [x] go on"; got != want {
		t.Errorf("the menu is %q, want %q", got, want)
	}
	if got, want := ansi.Strip(m.statusLine(80)), "copy · quote · wdym? · yes · x go on"; strings.TrimSpace(got) != want {
		t.Errorf("drawn as %q, want %q", got, want)
	}
}

func TestALabelIsOneShortLine(t *testing.T) {
	m := menu{
		{key: "a", insert: "first\nsecond\tthird"},
		{key: "z", insert: "a very long text that would fill the whole row"},
	}
	want := "[a] first second third · [z] a very long text th…"
	if got := m.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAnEntrysKeyAddsToTheInputWithoutSending(t *testing.T) {
	for name, c := range map[string]struct{ key, input, want string }{
		"w":                     {"w", "", "> one\n\nwdym?"},
		"y":                     {"y", "", "> one\n\nyes"},
		"without quote":         {"x", "", "go on"},
		"a draft":               {"w", "hello", "hello\n> one\n\nwdym?"},
		"a draft without quote": {"x", "hello", "hello\ngo on"},
		"a draft ending a line": {"x", "hello\n", "hello\ngo on"},
	} {
		m, copied := selecting(t, 40, nil)
		configure(t, m, exampleEntries)
		m.events(appended(1, "one"))
		m.typed(c.input)
		m.input.MoveToBegin()
		multiClick(t, m, 2, 0, 2)
		_, cmd := m.Update(tea.KeyPressMsg{Code: rune(c.key[0]), Text: c.key})
		if cmd != nil {
			perform(t, m, cmd)
		}
		if got := m.input.Value(); got != c.want {
			t.Errorf("%s: the input holds %q, want %q", name, got, c.want)
		}
		lines := strings.Split(c.want, "\n")
		if m.input.Line() != len(lines)-1 || m.input.Column() != len(lines[len(lines)-1]) {
			t.Errorf("%s: the cursor is at line %d, column %d", name, m.input.Line(), m.input.Column())
		}
		checkMenu(t, m, name, false)
		if len(m.pending) != 0 || len(*copied) != 0 {
			t.Errorf("%s: sent %v, copied %q", name, m.pending, *copied)
		}
	}
}

func TestEnterSendsWhatAnEntryAddedAndWhatIsTypedAfter(t *testing.T) {
	for typed, want := range map[string]string{"": "> one\n\nwdym?", " Why?": "> one\n\nwdym? Why?"} {
		m, _ := selecting(t, 40, nil)
		configure(t, m, exampleEntries)
		m.events(appended(1, "one"))
		multiClick(t, m, 2, 0, 2)
		m.typed("w" + typed)
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m.Update(result(cmd))
		if got := m.api.(*fakeAPI).sent; !slices.Equal(got, []string{want}) {
			t.Errorf("sent %q, want %q", got, want)
		}
	}
}

func TestWithoutEntriesTheMenuIsCopyAndQuote(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	configure(t, m, "")
	m.events(appended(1, "one"))
	multiClick(t, m, 2, 0, 2)
	checkMenu(t, m, "no entries", true)
	m.typed("wy")
	if m.input.Value() != "" {
		t.Errorf("the input holds %q", m.input.Value())
	}
}

func TestAnEntryKeepsADraftsImage(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	configure(t, m, exampleEntries)
	m.events(appended(1, "one"))
	m.typed("see ")
	m.pasteImage(t, picture(t, 20, 10, color.White))
	draft := m.input.Value()
	x, y := find(t, m, "one")
	multiClick(t, m, x, y, 2)
	m.typed("y")
	if got, want := m.input.Value(), draft+"\n> one\n\nyes"; got != want || !slices.Equal(m.draftNumbers(), []int{1}) {
		t.Errorf("the input holds %q with images %v, want %q", got, m.draftNumbers(), want)
	}
}
