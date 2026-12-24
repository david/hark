package main

import (
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type point struct{ line, col int }

func (p point) before(q point) bool {
	return p.line < q.line || p.line == q.line && p.col < q.col
}

// Points are in the content's lines, not the screen's, so a selection holds still while the view scrolls.
type selection struct {
	dragging     bool
	shown        bool
	anchor, head point
	x, y, edge   int
	// A multi-click's pieces are those it chose; a drag's follow from its ends.
	pieces []piece
}

// A piece is one row's part of the selection: the columns to highlight, and the text to copy for them, with what joins
// it to the piece before.
type piece struct {
	line, left, right int
	text              string
}

// The terminal reports only single clicks, so they are counted by time and place.
type clicks struct {
	n  int
	at time.Time
	p  point
}

type copyDue int

const clickEvery = 400 * time.Millisecond

type dragTick int

const dragEvery = 50 * time.Millisecond

func (s selection) span() (point, point) {
	if s.head.before(s.anchor) {
		return s.head, s.anchor
	}
	return s.anchor, s.head
}

type copiedMsg struct{ err error }

func (m *model) point(x, y int) point {
	return point{m.view.YOffset() + y, max(0, x)}
}

func (m *model) mouse(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return m.click(msg)
	case tea.MouseMotionMsg:
		if m.sel.dragging {
			return m.drag(msg.X, msg.Y)
		}
	case dragTick:
		if m.sel.dragging && m.sel.edge != 0 && int(msg) == m.dragTicks {
			m.scrollEdge()
			m.sel.head = m.point(m.sel.x, m.sel.y)
			m.sel.shown = m.sel.head != m.sel.anchor
			return m.tick()
		}
	case tea.MouseReleaseMsg:
		if !m.sel.dragging {
			return nil
		}
		// A click on the top row isn't a drag to the edge.
		if m.sel.shown || msg.X != m.sel.x || msg.Y != m.sel.y {
			m.drag(msg.X, msg.Y)
		}
		m.sel.dragging = false
		if !m.sel.shown {
			return nil
		}
		m.clicks = clicks{}
		return m.copy(m.selectedText())
	}
	return nil
}

func (m *model) click(msg tea.MouseClickMsg) tea.Cmd {
	m.sel = selection{}
	if msg.Button != tea.MouseLeft || msg.Y >= m.view.Height() {
		m.clicks = clicks{}
		return m.copyNow()
	}
	p, now, last := m.point(msg.X, msg.Y), m.now(), m.clicks
	if last.n == 0 || now.Sub(last.at) >= clickEvery || p.line != last.p.line || max(p.col-last.p.col, last.p.col-p.col) > 1 {
		m.clicks = clicks{1, now, p}
		m.sel = selection{dragging: true, anchor: p, head: p, x: msg.X, y: msg.Y}
		return m.copyNow()
	}
	m.clicks = clicks{last.n + 1, now, last.p}
	m.toCopy = nil
	m.copyTicks++
	pieces := m.clicked(last.p, last.n+1)
	if len(pieces) == 0 {
		return nil
	}
	end := pieces[len(pieces)-1]
	m.sel = selection{shown: true, pieces: pieces, anchor: point{pieces[0].line, pieces[0].left}, head: point{end.line, end.right - 1}}
	text, n := m.selectedText(), m.copyTicks
	m.toCopy = &text
	return tea.Tick(clickEvery, func(time.Time) tea.Msg { return copyDue(n) })
}

// copyNow copies what a multi-click chose, once no further click can change it.
func (m *model) copyNow() tea.Cmd {
	if m.toCopy == nil {
		return nil
	}
	text := *m.toCopy
	m.toCopy = nil
	return m.copy(text)
}

func (m *model) copy(text string) tea.Cmd {
	return tea.Batch(tea.SetClipboard(text), func() tea.Msg {
		if m.copier == nil {
			return copiedMsg{}
		}
		return copiedMsg{m.copier(text)}
	})
}

// The view has nothing above its top row, so that row is the top edge; held at an edge, the drag keeps scrolling.
func (m *model) drag(x, y int) tea.Cmd {
	was := m.sel.edge
	m.sel.edge = 0
	switch {
	case y <= 0:
		m.sel.edge, y = -1, 0
	case y >= m.view.Height():
		m.sel.edge, y = 1, m.view.Height()-1
	}
	m.sel.x, m.sel.y = x, y
	m.scrollEdge()
	m.sel.head = m.point(x, y)
	m.sel.shown = m.sel.head != m.sel.anchor
	if m.sel.edge != 0 && was == 0 {
		m.dragTicks++
		return m.tick()
	}
	return nil
}

func (m *model) tick() tea.Cmd {
	n := m.dragTicks
	return tea.Tick(dragEvery, func(time.Time) tea.Msg { return dragTick(n) })
}

func (m *model) scrollEdge() {
	switch m.sel.edge {
	case -1:
		m.view.ScrollUp(1)
	case 1:
		m.view.ScrollDown(1)
	}
	m.atEnd = m.view.AtBottom()
}

func (m *model) selectedText() string {
	var b strings.Builder
	for _, p := range m.selected() {
		b.WriteString(p.text)
	}
	return b.String()
}

// selected is the selection's one account of itself: the copy is its text and the highlight its columns.
func (m *model) selected() []piece {
	if m.sel.pieces != nil {
		return m.sel.pieces
	}
	return m.between(m.sel.span())
}

// between is what a drag from one point to the other selects, less the empty rows at its ends.
func (m *model) between(from, to point) []piece {
	var out []piece
	end := 0
	for i := max(0, from.line); i <= to.line && i < len(m.lines); i++ {
		r := m.rowAt(i)
		if r.kind == hiddenRow {
			continue
		}
		left, right := r.left, math.MaxInt
		if i == from.line {
			left = max(left, from.col)
		}
		if i == to.line {
			right = to.col + 1
		}
		cells := slices.DeleteFunc(r.cells(i, r.left), func(c cell) bool { return !c.within(left, right) })
		for len(cells) > 0 && strings.Trim(cells[len(cells)-1].text, " \t\r") == "" {
			cells = cells[:len(cells)-1]
		}
		if len(out) == 0 && len(cells) == 0 {
			continue
		}
		p := piece{line: i}
		if len(out) > 0 {
			p.text = r.separator()
		}
		for j, c := range cells {
			if j == 0 {
				p.left = c.col
			}
			p.right = c.col + c.width
			p.text += c.text
		}
		out = append(out, p)
		if len(cells) > 0 {
			end = len(out)
		}
	}
	return out[:end]
}

func (m *model) rowAt(line int) row {
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 || line-m.starts[i-1] >= len(m.partRows[i-1]) {
		return row{}
	}
	return m.partRows[i-1][line-m.starts[i-1]]
}

// clicked is what the nth click at a point selects: a word, then its sentence or line, then its block.
func (m *model) clicked(p point, n int) []piece {
	i, _ := slices.BinarySearch(m.starts, p.line+1)
	if i == 0 || p.line-m.starts[i-1] >= len(m.partRows[i-1]) {
		return nil
	}
	rows, at := m.partRows[i-1], p.line-m.starts[i-1]
	kind := rows[at].kind
	if kind == hiddenRow || kind == blankRow {
		return nil
	}
	if rows[at].columns != nil {
		return choose(tableCell(rows, at, m.starts[i-1], p.col), p, n, proseRow)
	}
	first := at
	for !rows[first].first && first > 0 && rows[first-1].kind == kind {
		first--
	}
	var cells []cell
	for j := first; j < len(rows) && rows[j].kind == kind && (j == first || !rows[j].first); j++ {
		if j > first {
			cells = append(cells, cell{text: rows[j].separator(), line: -1})
		}
		cells = append(cells, rows[j].cells(m.starts[i-1]+j, rows[j].start)...)
	}
	return choose(cells, p, n, kind)
}

// tableCell is the text of the cell at a row and column of a table, or nothing between cells.
func tableCell(rows []row, at, line, col int) []cell {
	j := slices.IndexFunc(rows[at].columns, func(c column) bool {
		return col >= rows[at].start+c.from-1 && col <= rows[at].start+c.to
	})
	if j < 0 || rows[at].columns[j].nth == 0 {
		return nil
	}
	first := at - rows[at].columns[j].nth + 1
	var out []cell
	for k := first; k < len(rows) && rows[k].columns != nil && rows[k].columns[j].nth == k-first+1; k++ {
		c := rows[k].columns[j]
		if k > first {
			out = append(out, cell{text: c.gap, line: -1})
		}
		cells := slices.DeleteFunc(rows[k].cells(line+k, rows[k].start+c.from), func(d cell) bool { return d.col >= rows[k].start+c.to })
		for len(cells) > 0 && cells[0].text == " " {
			cells = cells[1:]
		}
		for len(cells) > 0 && cells[len(cells)-1].text == " " {
			cells = cells[:len(cells)-1]
		}
		out = append(out, cells...)
	}
	return out
}

// choose is the part of the cells around a point that the nth click there selects.
func choose(cells []cell, p point, n int, kind rowKind) []piece {
	var text strings.Builder
	offsets := make([]int, len(cells))
	at, exact := -1, false
	for i, c := range cells {
		offsets[i] = text.Len()
		text.WriteString(c.text)
		if c.line == p.line && !exact && (at < 0 || c.col <= p.col) {
			at, exact = i, c.col <= p.col && p.col < c.col+c.width
		}
	}
	from, to := 0, 0
	switch {
	case n > 3:
		from, to = trimLines(text.String())
	case at < 0 || n == 2 && !exact:
		return nil
	case n == 2:
		from, to = wordAt(text.String(), offsets[at])
	case kind == proseRow:
		from, to = sentenceAt(text.String(), offsets[at])
	default:
		from, to = lineAt(text.String(), offsets[at])
	}
	lo, _ := slices.BinarySearch(offsets, from)
	hi, _ := slices.BinarySearch(offsets, to)
	var out []piece
	joint := ""
	for _, c := range cells[lo:hi] {
		if c.line < 0 {
			joint += c.text
			continue
		}
		if len(out) == 0 || out[len(out)-1].line != c.line {
			out = append(out, piece{line: c.line, left: c.col})
		}
		last := &out[len(out)-1]
		last.right = max(last.right, c.col+c.width)
		last.text += joint + c.text
		joint = ""
	}
	return out
}

func (m *model) highlight(lines []string) []string {
	if !m.sel.shown {
		return lines
	}
	lines = append([]string(nil), lines...)
	for _, p := range m.selected() {
		if p.left >= p.right || p.line >= len(lines) {
			continue
		}
		line := strings.ReplaceAll(lines[p.line], "\t", "    ")
		lines[p.line] = ansi.Truncate(line, p.left, "") + "\x1b[m" + colored.selected(ansi.Strip(ansi.Cut(line, p.left, p.right))) + ansi.TruncateLeft(line, p.right, "")
	}
	return lines
}
