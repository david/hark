package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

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
type menu []struct{ key, action string }

var menus = map[string]menu{
	"selection": {{"c", "copy-selection"}, {"q", "quote-selection"}},
}

// String marks each key with brackets, as plain text can't show its colour: [c]opy.
func (u menu) String() string {
	return u.draw(join, func(key ...string) string { return "[" + join(key...) + "]" })
}

// draw paints the actions' labels, with the key in each in a paint of its own.
func (u menu) draw(text, key paint) string {
	var labels []string
	for _, entry := range u {
		before, after, _ := strings.Cut(actions[entry.action].label, entry.key)
		labels = append(labels, text(before)+key(entry.key)+text(after))
	}
	return strings.Join(labels, text(dotSep))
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
		if entry.key == key {
			return m.run(entry.action)
		}
	}
	return nil
}

func (m *model) selected() bool { return m.sel.shown() }

func (m *model) showSelectionMenu() tea.Cmd {
	m.menu = menus["selection"]
	return nil
}

func (m *model) copySelection() tea.Cmd {
	text := m.sel.text
	m.deselect()
	return m.copy(text)
}

// quoteSelection leaves an empty line below the quote, as Markdown takes text right below one for a part of it.
func (m *model) quoteSelection() tea.Cmd {
	input := m.input.Value()
	if input != "" && !strings.HasSuffix(input, "\n") {
		input += "\n"
	}
	for line := range strings.SplitSeq(m.sel.text, "\n") {
		input += strings.TrimRight("> "+line, " \t\r") + "\n"
	}
	m.input.SetValue(input + "\n")
	m.deselect()
	return nil
}
