package main

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

// A layout is where a build of the content put its parts.
type layout struct {
	parts    []any
	partRows [][]row
	starts   []int
	above    int
}

// at is the part a line belongs to, with the gap after it, and the line's place in it; -1 above the first.
func (l layout) at(line int) (int, int) {
	i, _ := slices.BinarySearch(l.starts, line+1)
	if i == 0 {
		return -1, 0
	}
	return i - 1, line - l.starts[i-1]
}

// A carrier finds the text of one layout in the next, by what it says and not by where it is.
type carrier struct {
	was, is layout
	index   map[any]int
	twins   map[int]*twin
}

// A twin is what became of a part: its new index, or -1, and how many of its first rows are drawn as they were. Past
// those, its visible characters are matched one by one, so new wrapping, indents or colours don't matter.
type twin struct {
	index, same int
	old, new    []cell
	alike       int
}

func (c *carrier) twin(i int) *twin {
	if t, ok := c.twins[i]; ok {
		return t
	}
	t := &twin{index: c.find(c.was.parts[i])}
	c.twins[i] = t
	if t.index < 0 {
		return t
	}
	old, new := c.was.partRows[i], c.is.partRows[t.index]
	if len(old) == len(new) && len(old) > 0 && &old[0] == &new[0] {
		t.same = len(old)
		return t
	}
	for t.same < min(len(old), len(new)) && old[t.same].text == new[t.same].text {
		t.same++
	}
	t.old, t.new = visibleCells(old, t.same), visibleCells(new, t.same)
	for t.alike < min(len(t.old), len(t.new)) && t.old[t.alike].text == t.new[t.alike].text {
		t.alike++
	}
	return t
}

func (c *carrier) find(part any) int {
	if c.index == nil {
		c.index = make(map[any]int, len(c.is.parts))
		for i, p := range c.is.parts {
			c.index[p] = i
		}
	}
	if i, ok := c.index[part]; ok {
		return i
	}
	p, ok := part.(*pendingSend)
	if !ok {
		return -1
	}
	return slices.IndexFunc(c.is.parts, func(part any) bool {
		it, ok := part.(*conversation.Item)
		if !ok || it.Kind != conversation.UserMessage {
			return false
		}
		if p.messageID != "" {
			return it.MessageID == p.messageID
		}
		return it.Text == p.text && yours(it) && !slices.Contains(c.was.parts, part)
	})
}

// A table's borders move when a column gets wider, so they aren't compared.
const borders = "─│┌┬┐├┼┤└┴┘"

func visibleCells(rows []row, from int) []cell {
	var out []cell
	for i := from; i < len(rows); i++ {
		for _, c := range rows[i].cells(i, rows[i].left) {
			if strings.Trim(c.text, borders) != "" && strings.TrimSpace(c.text) != "" {
				out = append(out, c)
			}
		}
	}
	return out
}

// piece is where a piece's text is now, on more rows if it wraps differently, or nothing when it reads differently.
func (c *carrier) piece(p piece) []piece {
	i, at := c.was.at(p.line)
	if i < 0 {
		return nil
	}
	t := c.twin(i)
	if t.index < 0 {
		return nil
	}
	start := c.is.starts[t.index]
	if at < t.same {
		return []piece{{line: start + at, left: p.left, right: p.right}}
	}
	drawn := c.is.partRows[t.index]
	width := func(r row) int { return ansi.StringWidth(r.text) }
	wide := width(c.was.partRows[i][at])
	first, last, line, words := -1, -1, at, false
	for j, o := range t.old {
		if o.line <= at && j < t.alike {
			line = at + t.new[j].line - o.line
		}
		words = words || o.line == at
		if o.line == at && o.within(p.left, p.right) {
			if first < 0 {
				first = j
			}
			last = j
		}
	}
	if first < 0 {
		// Only borders, at the start or the end of a row.
		if line >= len(drawn) {
			return nil
		}
		if p.right == wide {
			p.right = width(drawn[line])
			if words {
				p.left += p.right - wide
			}
		}
		if slices.ContainsFunc(visibleCells(drawn[:line+1], line), func(n cell) bool { return n.within(p.left, p.right) }) {
			return nil
		}
		return []piece{{line: start + line, left: p.left, right: p.right}}
	}
	if last >= t.alike {
		return nil
	}
	var out []piece
	for _, n := range t.new[first : last+1] {
		if len(out) == 0 || out[len(out)-1].line != start+n.line {
			out = append(out, piece{line: start + n.line, left: n.col})
		}
		out[len(out)-1].right = n.col + n.width
	}
	indent := t.old[first].col - p.left
	out[0].left = min(out[0].left, max(drawn[t.new[first].line].left, out[0].left-indent))
	if end := t.old[last]; p.right == wide && p.right > end.col+end.width && (last+1 == len(t.new) || t.new[last+1].line > t.new[last].line) {
		out[len(out)-1].right = width(drawn[t.new[last].line])
	}
	return out
}

// point is where a point is now: as far from the character before it, or else after it, as it was, or in the same row
// of its part when the row has no text or is drawn as it was.
func (c *carrier) point(p point) (point, bool) {
	i, at := c.was.at(p.line)
	if i < 0 {
		return point{p.line - c.was.above, p.col}, true
	}
	t := c.twin(i)
	if t.index < 0 {
		return p, false
	}
	start := c.is.starts[t.index]
	near := -1
	for j, o := range t.old {
		if o.line == at && (near < 0 || o.col <= p.col) {
			near = j
		}
	}
	if near < 0 {
		return point{start + at, p.col}, true
	}
	if near >= t.alike {
		return p, false
	}
	return point{start + t.new[near].line, max(0, t.new[near].col+p.col-t.old[near].col)}, true
}

// pieces is where the text of all the pieces is now, or nothing when any of it reads differently.
func (c *carrier) pieces(was []piece) []piece {
	var moved []piece
	for _, p := range was {
		now := c.piece(p)
		if now == nil {
			return nil
		}
		moved = append(moved, now...)
	}
	return moved
}

// carry keeps the selection, and the place of the clicks so far, on their text in a new build of the content. A drag
// goes on from what its multi-click took, or from the end of its text that it began at, as what is around that may be
// gone or have grown, or from its anchor when it has no text or the text changed.
func (m *model) carry(c *carrier) {
	moved := c.pieces(m.sel.pieces)
	if m.sel.base.pieces = c.pieces(m.sel.base.pieces); !m.sel.base.shown() {
		m.sel.base = taken{}
	}
	if len(m.sel.pieces) > 0 && moved == nil {
		m.sel.text, m.menu = "", nil
	}
	m.sel.pieces = moved
	switch {
	case m.sel.dragging && m.sel.moved && m.sel.base.shown():
		m.sel.anchor, _ = ends(m.sel.base.pieces)
	case m.sel.dragging && m.sel.moved && moved != nil:
		first, last := ends(moved)
		if m.sel.anchor = first; m.sel.up {
			m.sel.anchor = last
		}
	case m.sel.dragging:
		anchor, ok := c.point(m.sel.anchor)
		m.sel.anchor, m.sel.dragging = anchor, ok
	}
	if !m.sel.active() {
		m.deselect()
	}
	if m.clicks.n > 0 {
		at, ok := c.point(m.clicks.p)
		if m.clicks.p = at; !ok {
			m.clicks = clicks{}
		}
	}
}

// grips are the points that must stay where they are on the screen while selecting, best first.
func (m *model) grips(height int) []point {
	var out []point
	top := m.view.YOffset()
	shows := func(line int) bool { return line >= top && line < top+height }
	if i := slices.IndexFunc(m.sel.pieces, func(p piece) bool { return shows(p.line) }); i >= 0 {
		out = append(out, point{m.sel.pieces[i].line, m.sel.pieces[i].left})
	}
	if m.sel.dragging && shows(m.sel.anchor.line) {
		out = append(out, m.sel.anchor)
	}
	return out
}

// pad adds empty rows above or below the content when the view can't otherwise begin at a line of it, as when all of
// it fits the window.
func (m *model) pad(at int) {
	above := max(0, -at)
	if by := above - m.above; by != 0 {
		m.lines = append(make([]string, above), m.lines[m.above:]...)
		m.above = above
		for i := range m.starts {
			m.starts[i] += by
			m.ends[i] += by
		}
		for i := range m.placed {
			m.placed[i].line += by
		}
		for _, t := range []*taken{&m.sel.taken, &m.sel.base} {
			t.pieces = slices.Clone(t.pieces)
			for i := range t.pieces {
				t.pieces[i].line += by
			}
		}
		m.sel.anchor.line += by
		m.clicks.p.line += by
	}
	m.below = 0
	if at > 0 {
		m.below = max(0, at+m.view.Height()-len(m.lines))
	}
}
