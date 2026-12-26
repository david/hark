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

// Points are in the content's lines, not the screen's, so a selection holds still while the view scrolls, and carry
// moves them along with their text. While there is a selection the view doesn't follow the end.
type selection struct {
	dragging bool
	// multi is a multi-click still held down, which moving the mouse further than a jitter turns into a drag.
	multi, moved bool
	// stuck is a drag that began on what sticks at the top, and selects only from that message, whatever sticks later.
	// Any other selects only from what is below, so no drag copies the text hidden between the two.
	stuck bool
	// up is whether the drag goes up from its anchor.
	up bool
	// resume is whether the view goes back to following the end once the selection is gone.
	resume     bool
	anchor     point
	x, y, edge int
	taken
	// words is a drag from a multi-click, which adds whole words to base, what the multi-click took.
	words bool
	base  taken
}

type taken struct {
	pieces []piece
	text   string
}

func (t taken) shown() bool { return len(t.pieces) > 0 }

func (s selection) active() bool { return s.dragging || s.shown() }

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

const clickEvery = 400 * time.Millisecond

type dragTick int

const dragEvery = 50 * time.Millisecond

type copiedMsg struct{ err error }

func (m *model) point(x, y int) point {
	if s := m.stuck(); y >= 0 && y < s.covered() {
		if y == s.covered()-1 {
			// Its bottom edge is the end of the text above it: the line drawn there comes after rows that don't show.
			return point{s.line(y - 1), m.width}
		}
		return point{s.line(y), max(0, x)}
	}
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
			m.reach()
			return m.tick()
		}
	case tea.MouseReleaseMsg:
		if m.sel.dragging {
			return m.release(msg.X, msg.Y)
		}
	case tea.MouseWheelMsg:
		m.wheel(msg.Button)
	}
	return nil
}

func (m *model) click(msg tea.MouseClickMsg) tea.Cmd {
	m.deselect()
	if msg.Button != tea.MouseLeft || msg.Y >= m.view.Height() {
		m.clicks = clicks{}
		return nil
	}
	p, now, last := m.point(msg.X, msg.Y), m.now(), m.clicks
	m.sel = selection{dragging: true, resume: m.atEnd, stuck: msg.Y < m.stuck().covered(), anchor: p, x: msg.X, y: msg.Y}
	m.atEnd = false
	if last.n == 0 || now.Sub(last.at) >= clickEvery || !near(p, last.p) {
		m.clicks = clicks{1, now, p}
		return nil
	}
	m.clicks = clicks{last.n + 1, now, last.p}
	m.sel.multi, m.sel.words = true, true
	m.take(m.clicked(last.p, last.n+1))
	m.sel.base = m.sel.taken
	return m.run("show-selection-menu")
}

// near allows for the mouse moving a little during a multi-click.
func near(p, q point) bool { return p.line == q.line && max(p.col-q.col, q.col-p.col) <= 1 }

func (m *model) release(x, y int) tea.Cmd {
	if x != m.sel.x || y != m.sel.y {
		m.drag(x, y)
	}
	m.sel.dragging = false
	if !m.sel.shown() {
		m.deselect()
	}
	return m.run("show-selection-menu")
}

func (m *model) wheel(button tea.MouseButton) {
	switch button {
	case tea.MouseWheelUp:
		m.view.ScrollUp(wheelLines)
	case tea.MouseWheelDown:
		m.view.ScrollDown(wheelLines)
	default:
		return
	}
	end := m.showsEnd()
	switch {
	case m.sel.dragging:
		m.sel.resume = end
		m.moved()
		m.reach()
	case m.sel.shown():
		m.sel.resume, m.atEnd = end, end && button == tea.MouseWheelDown
	default:
		m.atEnd = end
	}
}

// showsEnd is whether the content's last line is in view, whatever is padded below it.
func (m *model) showsEnd() bool { return m.view.YOffset()+m.view.Height() >= len(m.lines) }

func (m *model) deselect() {
	m.atEnd = m.atEnd || m.sel.resume
	m.sel, m.menu = selection{}, nil
}

// take selects the pieces, unless there is no text in them.
func (m *model) take(pieces []piece) {
	m.sel.text = textOf(pieces)
	m.sel.pieces = slices.DeleteFunc(pieces, func(p piece) bool { return strings.TrimSpace(p.text) == "" })
	if !m.sel.shown() {
		m.sel.text = ""
	}
}

func (m *model) copy(text string) tea.Cmd {
	return tea.Batch(tea.SetClipboard(text), func() tea.Msg {
		if m.copier == nil {
			return copiedMsg{}
		}
		return copiedMsg{m.copier(text)}
	})
}

// The view has nothing above its top row, so that row, or all that sticks there, is the top edge; held at an edge, the
// drag keeps scrolling.
func (m *model) drag(x, y int) tea.Cmd {
	if !m.sel.moved && near(m.point(x, y), m.sel.anchor) {
		m.sel.x, m.sel.y = x, y
		if !m.sel.multi {
			m.reach()
		}
		return nil
	}
	m.moved()
	was := m.sel.edge
	m.sel.edge = 0
	s := m.stuck()
	switch {
	case m.sel.stuck:
		y = max(0, y)
	case y < max(1, s.covered()):
		m.sel.edge, y = -1, max(0, y)
	case y >= m.view.Height():
		m.sel.edge, y = 1, m.view.Height()-1
	}
	m.sel.x, m.sel.y = x, y
	m.scrollEdge()
	m.reach()
	if m.sel.edge != 0 && was == 0 {
		m.dragTicks++
		return m.tick()
	}
	return nil
}

func (m *model) moved() {
	m.sel.moved, m.sel.multi, m.clicks, m.menu = true, false, clicks{}, nil
}

// reach selects from the anchor to the mouse. A drag of what stuck keeps what it selected while its message is off the
// screen.
func (m *model) reach() {
	head, ok := m.head()
	if !ok {
		return
	}
	m.sel.up = head.before(m.sel.anchor)
	switch {
	case m.sel.words:
		m.reachWords(head)
	case head == m.sel.anchor:
		m.take(nil)
	default:
		m.take(m.between(m.sel.anchor, head))
	}
}

// reachWords selects what the multi-click took and the words from there to the mouse. If it took nothing, as on a
// space, the words begin at the one nearest the anchor.
func (m *model) reachWords(head point) {
	m.sel.taken = m.sel.base
	if !m.sel.shown() {
		m.take(m.wordTowards(m.sel.anchor, head))
	}
	if !m.sel.shown() {
		return
	}
	from, to := ends(m.sel.pieces)
	first, last := from, to
	switch {
	case head.before(from):
		if word := m.wordTowards(head, from); word != nil {
			first, _ = ends(word)
		}
	case to.before(head):
		if word := m.wordTowards(head, to); word != nil {
			_, last = ends(word)
		}
	}
	if first.before(from) || to.before(last) {
		m.take(m.between(first, last))
	}
}

// wordTowards is the first word on the way from one point to the other.
func (m *model) wordTowards(at, goal point) []piece {
	from, to, back := at, goal, goal.before(at)
	if back {
		from, to = goal, at
	}
	first, last := max(m.above, from.line), min(to.line, len(m.lines)-1)
	for i := range last - first + 1 {
		line := first + i
		if back {
			line = last - i
		}
		cells := m.cellsBetween(line, from, to)
		if back {
			slices.Reverse(cells)
		}
		for _, c := range cells {
			if strings.TrimSpace(c.text) == "" {
				continue
			}
			if word := m.clicked(point{line, c.col}, 2); word != nil {
				return word
			}
		}
	}
	return nil
}

// ends are the first and last points of the pieces.
func ends(pieces []piece) (point, point) {
	first, last := pieces[0], pieces[len(pieces)-1]
	return point{first.line, first.left}, point{last.line, max(last.left, last.right-1)}
}

// head is the point the mouse has dragged to, on the side of what sticks that the drag began on, if that shows.
func (m *model) head() (point, bool) {
	s, y := m.stuck(), m.sel.y
	if m.sel.stuck {
		return m.headIn(s)
	}
	if m.sel.edge < 0 {
		y = 0
	}
	return m.point(m.sel.x, max(y, s.covered())), true
}

// headIn is head for a drag that stays in the message it began on.
func (m *model) headIn(s stuck) (point, bool) {
	if s.holds(m.sel.anchor.line) {
		return m.point(m.sel.x, min(m.sel.y, s.covered()-1)), true
	}
	i, _ := m.layout().at(m.sel.anchor.line)
	top := m.view.YOffset() + s.covered()
	if i < 0 || m.ends[i] <= top || m.starts[i] >= m.view.YOffset()+m.view.Height() {
		return point{}, false
	}
	head := m.point(m.sel.x, min(m.sel.y, m.view.Height()-1))
	switch {
	case head.line < m.starts[i]:
		head = point{m.starts[i], 0}
	case head.line >= m.ends[i]:
		head = point{m.ends[i] - 1, m.width}
	}
	return head, true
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
		m.sel.resume = m.sel.resume || m.showsEnd()
	}
}

func textOf(pieces []piece) string {
	var b strings.Builder
	for _, p := range pieces {
		b.WriteString(p.text)
	}
	return b.String()
}

// between is what a drag from one point to the other selects, less the empty rows at its ends.
func (m *model) between(from, to point) []piece {
	if to.before(from) {
		from, to = to, from
	}
	var out []piece
	end := 0
	for i := max(m.above, from.line); i <= to.line && i < len(m.lines); i++ {
		r := m.rowAt(i)
		if r.kind == hiddenRow {
			continue
		}
		cells := m.cellsBetween(i, from, to)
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

// cellsBetween is the part of a line's text between two points.
func (m *model) cellsBetween(line int, from, to point) []cell {
	r := m.rowAt(line)
	left, right := r.left, math.MaxInt
	if line == from.line {
		left = max(left, from.col)
	}
	if line == to.line {
		right = to.col + 1
	}
	return slices.DeleteFunc(r.cells(line, r.left), func(c cell) bool { return !c.within(left, right) })
}

func (m *model) rowAt(line int) row {
	i, at := m.layout().at(line)
	if i < 0 || at >= len(m.partRows[i]) {
		return row{}
	}
	return m.partRows[i][at]
}

// clicked is what the nth click at a point selects: a word, then its sentence or line, then its block.
func (m *model) clicked(p point, n int) []piece {
	i, at := m.layout().at(p.line)
	if i < 0 || at >= len(m.partRows[i]) {
		return nil
	}
	rows, start := m.partRows[i], m.starts[i]
	kind := rows[at].kind
	if kind == hiddenRow || kind == blankRow {
		return nil
	}
	if rows[at].columns != nil {
		return choose(tableCell(rows, at, start, p.col), p, n, proseRow)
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
		cells = append(cells, rows[j].cells(start+j, rows[j].start)...)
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
	if !m.sel.shown() {
		return lines
	}
	lines = append([]string(nil), lines...)
	for _, p := range m.sel.pieces {
		if p.left >= p.right || p.line >= len(lines) {
			continue
		}
		line := strings.ReplaceAll(lines[p.line], "\t", "    ")
		lines[p.line] = ansi.Truncate(line, p.left, "") + "\x1b[m" + colored.selected(ansi.Strip(ansi.Cut(line, p.left, p.right))) + ansi.TruncateLeft(line, p.right, "")
	}
	return lines
}
