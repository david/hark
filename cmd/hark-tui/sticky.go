package main

import (
	"image"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client/conversation"
)

const (
	// Below this height of the conversation nothing sticks, so what sticks takes a third of it at most.
	stickyHeight = 12
	stickyText   = 2
	bandEdges    = 2
)

// sticky is one of your messages: its part, and how many rows of text it has.
type sticky struct{ part, text int }

// stuck is your message drawn over the view's top rows. The content's rows keep their places below it, so nothing moves
// as it shrinks. The zero value is none.
type stuck struct {
	part, start, end int
	// text is the rows of its text; height is the box's, of which the first gone are pushed off the top.
	text, height, gone int
}

// covered is how many of the view's rows the box is drawn over.
func (s stuck) covered() int { return s.height - s.gone }

func (s stuck) holds(line int) bool { return s.height > 0 && line >= s.start && line < s.end }

// line is the content's line that a covered row shows.
func (s stuck) line(y int) int {
	if y+s.gone == s.height-1 {
		return s.end - 1
	}
	return s.start + y + s.gone
}

// row is where the box shows one of its message's lines, if it does.
func (s stuck) row(line int) (int, bool) {
	y := line - s.start - s.gone
	if line == s.end-1 {
		y = s.covered() - 1
	}
	return y, s.holds(line) && y >= 0 && y < s.covered() && s.line(y) == line
}

// cut is the row that says there is more of the text than the box shows, or -1.
func (s stuck) cut() int {
	if shown := s.height - bandEdges; shown < s.text {
		return shown - s.gone
	}
	return -1
}

func (m *model) stuck() stuck { return m.stuckAt(m.view.YOffset()) }

// stuckAt is what sticks with the view at an offset: the last of your messages that begins above it, until the next one
// pushes it off. One that failed to send doesn't stick, as no reply answers it.
func (m *model) stuckAt(offset int) stuck {
	if m.view.Height() < stickyHeight {
		return stuck{}
	}
	n, _ := slices.BinarySearchFunc(m.sticky, offset, func(s sticky, offset int) int { return m.starts[s.part] - offset })
	if n == 0 {
		return stuck{}
	}
	last := m.sticky[n-1]
	s := stuck{part: last.part, start: m.starts[last.part], end: m.ends[last.part], text: last.text}
	full, least := s.end-s.start, bandEdges+min(stickyText, s.text)
	s.height = max(least, s.end-offset)
	if full > m.view.Height() && s.height > least {
		return stuck{}
	}
	limit := m.ends[len(m.ends)-1]
	if n < len(m.sticky) {
		limit = m.ends[m.sticky[n].part-1]
	}
	if limit <= offset {
		return stuck{}
	}
	s.gone = max(0, s.height-(limit-offset))
	return s
}

func sticks(part any) bool {
	switch it := part.(type) {
	case *pendingSend:
		return it.err == nil
	case *conversation.Item:
		return it.Kind == conversation.UserMessage && yours(it)
	}
	return false
}

// textRows is how many of the n rows of one of your messages are its text.
func (m *model) textRows(part any, n int) int {
	if n == oneRowBand {
		return 1
	}
	thumbs := 0
	if it, ok := part.(*conversation.Item); ok {
		_, thumbs = m.styles.cell.boxes(shapes(it.Images), m.width)
	}
	return n - bandEdges - bandFoot - thumbs
}

// conversation is the view's rows, with what sticks drawn over the top ones.
func (m *model) conversation() string {
	view := m.view.View()
	s := m.stuck()
	if s.covered() == 0 {
		return view
	}
	rows := strings.Split(view, "\n")
	for y := range min(s.covered(), len(rows)) {
		rows[y] = m.painting[s.line(y)]
		if y == s.cut() {
			rows[y] = m.ellipsis(s, rows[y])
		}
	}
	return strings.Join(rows, "\n")
}

// ellipsis puts a … after the text of the last row that shows, or over its last cell when it is full.
func (m *model) ellipsis(s stuck, drawn string) string {
	look := m.styles.theme.you
	if it, ok := m.parts[s.part].(*conversation.Item); !ok || it.Queued {
		look = m.styles.theme.youQueued
	}
	text := 0
	if cells := m.rowAt(s.line(s.cut())).cells(0, 0); len(cells) > 0 {
		last := cells[len(cells)-1]
		text = last.col + last.width
	}
	col := min(max(bandEdge, text), bandInner(m.width))
	left := ansi.Truncate(drawn, col, "")
	mark := strings.Repeat(" ", col-ansi.StringWidth(left)) + "…"
	return left + ansi.ResetStyle + lipgloss.NewStyle().Foreground(look.text).Background(look.fill).Render(mark) + ansi.TruncateLeft(drawn, col+1, "")
}

// screenRow is the row of the view that shows a line of the content, if one does.
func (m *model) screenRow(line int) (int, bool) {
	s := m.stuck()
	if y, ok := s.row(line); ok {
		return y, true
	}
	y := line - m.view.YOffset()
	return y, y >= s.covered() && y < m.view.Height()
}

// pictureAt is the row a picture goes in and the part of the view that may show it.
func (m *model) pictureAt(s stuck, p placement) (int, image.Rectangle) {
	if s.holds(p.line) {
		return p.line - s.start - s.gone, image.Rect(0, 0, m.width, s.covered()-1)
	}
	return p.line - m.view.YOffset(), image.Rect(0, s.covered(), m.width, m.view.Height())
}

// pageDown goes as far as it can without a line that was below the view ending up behind what sticks.
func (m *model) pageDown() {
	below := m.view.YOffset() + m.view.Height()
	to := min(below, m.view.TotalLineCount()-m.view.Height())
	for to > m.view.YOffset()+1 && to+m.stuckAt(to).covered() > below {
		to--
	}
	if to > m.view.YOffset() {
		m.view.SetYOffset(to)
	}
}

// pageUp ends the view at the line above the first that isn't behind what sticks.
func (m *model) pageUp() {
	m.view.SetYOffset(m.view.YOffset() + m.stuck().covered() - m.view.Height())
}
