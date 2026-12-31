package main

import tea "charm.land/bubbletea/v2"

// A pointerShape is OSC 22 of kitty's pointer shapes protocol. Terminals without it ignore it.
type pointerShape string

const (
	handPointer   pointerShape = "\x1b]22;pointer\x1b\\"
	normalPointer pointerShape = "\x1b]22;\x1b\\"
)

// A pointer is where the mouse was last seen on the screen, as nothing tells when it leaves the window, and its shape.
type pointer struct {
	seen bool
	x, y int
	hand bool
	// sending is whether a shape is on its way to the terminal. The next one waits for it, as commands run at once and
	// could overtake each other.
	sending bool
}

// follow takes in what a message says of the pointer, and says whether that may be all there is to it: it moved, or its
// shape was written.
func (p *pointer) follow(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.MouseMsg:
		at := msg.Mouse()
		p.seen, p.x, p.y = true, at.X, at.Y
		_, moved := msg.(tea.MouseMotionMsg)
		return moved
	case tea.RawMsg:
		if _, ok := msg.Msg.(pointerShape); ok {
			p.sending = false
			return true
		}
	}
	return false
}

// shapePointer makes the pointer a hand over what a click opens, closes or copies. It is asked after every message, as
// the content can change under a pointer that stays.
func (m *model) shapePointer() tea.Cmd {
	x, y := m.pointer.x, m.pointer.y
	hand := m.pointer.seen && !m.sel.shown() && !m.sel.moved && (m.overID(x, y) || y < m.view.Height() && m.runAt(m.view.YOffset()+y) != nil)
	if m.pointer.sending || hand == m.pointer.hand {
		return nil
	}
	m.pointer.hand, m.pointer.sending = hand, true
	if hand {
		return tea.Raw(handPointer)
	}
	return tea.Raw(normalPointer)
}
