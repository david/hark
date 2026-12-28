package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const menuLabelWidth = 20

// An action is something the user can have done, by its name in actions. Nothing happens when it isn't available.
type action struct {
	label     string
	available func(*model) bool
	run       func(*model) tea.Cmd
}

var actions = map[string]action{
	"copy-selection":      {"copy", (*model).selected, (*model).copySelection},
	"quote-selection":     {"quote", (*model).selected, (*model).quoteSelection},
	"show-selection-menu": {"selection menu", (*model).selected, (*model).showSelectionMenu},
}

// A menu is the keys that run actions while it is open, in the order the bottom row shows them. Until it closes, the
// keyboard does nothing else, but for Esc, which closes it.
type menu []menuItem

// A menuItem without an action is one from tui.toml, which adds to the input.
type menuItem struct {
	key, action, insert string
	quote               bool
}

var menus = map[string]menu{
	"selection": {{key: "c", action: "copy-selection"}, {key: "q", action: "quote-selection"}},
}

// String marks each key with brackets, as plain text can't show its colour: [c]opy.
func (u menu) String() string {
	return u.draw(join, func(key ...string) string { return "[" + join(key...) + "]" })
}

// draw paints the items' labels, with the key in each, or before it, in a paint of its own.
func (u menu) draw(text, key paint) string {
	var labels []string
	for _, entry := range u {
		label := entry.label()
		before, after, found := strings.Cut(label, entry.key)
		if !found {
			before, after = "", " "+label
		}
		labels = append(labels, text(before)+key(entry.key)+text(after))
	}
	return strings.Join(labels, text(dotSep))
}

func (i menuItem) label() string {
	if i.action != "" {
		return actions[i.action].label
	}
	return ansi.Truncate(strings.Join(strings.Fields(i.insert), " "), menuLabelWidth, "…")
}

func (m *model) run(name string) tea.Cmd {
	a := actions[name]
	if !a.available(m) {
		return nil
	}
	return a.run(m)
}

func (m *model) menuKey(key string) tea.Cmd {
	if key == "esc" {
		m.deselect()
		return nil
	}
	for _, entry := range m.menu {
		if entry.key != key {
			continue
		}
		if entry.action != "" {
			return m.run(entry.action)
		}
		m.addToInput(entry.quote, entry.insert)
		return nil
	}
	return nil
}

func (m *model) selected() bool { return m.sel.shown() }

func (m *model) showSelectionMenu() tea.Cmd {
	m.menu = slices.Concat(menus["selection"], m.configured)
	return nil
}

func (m *model) copySelection() tea.Cmd {
	text := m.sel.text
	m.deselect()
	return m.copy(text)
}

func (m *model) quoteSelection() tea.Cmd {
	m.addToInput(true, "")
	return nil
}

// addToInput leaves an empty line below the quote, as Markdown takes text right below one for a part of it.
func (m *model) addToInput(quote bool, text string) {
	input := m.input.Value()
	if input != "" && !strings.HasSuffix(input, "\n") {
		input += "\n"
	}
	if quote {
		for line := range strings.SplitSeq(m.sel.text, "\n") {
			input += strings.TrimRight("> "+line, " \t\r") + "\n"
		}
		input += "\n"
	}
	m.input.SetValue(input + text)
	m.deselect()
}
