package main

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client/conversation"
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
}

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
		m.sel = selection{}
		if msg.Button == tea.MouseLeft && msg.Y < m.view.Height() {
			p := m.point(msg.X, msg.Y)
			m.sel = selection{dragging: true, anchor: p, head: p}
		}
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
		m.drag(msg.X, msg.Y)
		m.sel.dragging = false
		if !m.sel.shown {
			return nil
		}
		text := m.selectedText()
		return tea.Batch(tea.SetClipboard(text), func() tea.Msg {
			if m.copier == nil {
				return copiedMsg{}
			}
			return copiedMsg{m.copier(text)}
		})
	}
	return nil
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
	from, to := m.sel.span()
	var lines []string
	for i := from.line; i <= to.line && i < len(m.lines); i++ {
		if text, last, ok := m.truncatedCopy(i, from, to); ok {
			lines = append(lines, text)
			i = last
			continue
		}
		if m.skipRow(i) {
			continue
		}
		line := ansi.Strip(m.lines[i])
		left, right := 0, m.copyTo(i, ansi.StringWidth(line))
		if i == from.line {
			left = from.col
		}
		if i == to.line {
			right = min(right, to.col+1)
		}
		left = max(left, m.copyFrom(i))
		var text string
		if left < right {
			text = ansi.Cut(line, left, right)
		}
		lines = append(lines, strings.TrimRight(text, " "))
	}
	return strings.Join(lines, "\n")
}

// Messages and the agent's replies have a cell before their text, every other entry and a one-row message the columns
// for its icon, so its text starts in column 5. Those, a sender's name and a code block's own indent are layout, so a
// copy leaves them out.
func (m *model) copyFrom(line int) int {
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 {
		return gutter
	}
	if isBand(m.parts[i-1]) {
		if row, col := m.senderEnd(i - 1); line-m.starts[i-1] == row {
			return col
		}
		return m.textCol(i - 1)
	}
	it, ok := m.parts[i-1].(*conversation.Item)
	if !ok || it.Kind != conversation.AssistantText {
		return gutter
	}
	from := bandEdge
	if r := m.renders[it]; r != nil {
		if _, code := slices.BinarySearch(r.blocks.code, line-m.starts[i-1]); code {
			from += codeShift
		}
	}
	return from
}

func isBand(part any) bool {
	switch it := part.(type) {
	case *conversation.Item:
		return it.Kind == conversation.UserMessage
	case *pendingSend:
		return true
	}
	return false
}

// A copy leaves out a band's edge rows, empty row and footer, why your message wasn't sent, the rows of another
// session's message that hold only its sender's name, and the rows its thumbnails cover, with the empty ones
// between them.
func (m *model) skipRow(line int) bool {
	if slices.ContainsFunc(m.placed, func(p placement) bool { return line >= p.line-p.above && line < p.line+p.rows }) {
		return true
	}
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 || line >= m.ends[i-1] || !isBand(m.parts[i-1]) {
		return false
	}
	if m.oneRow(i - 1) {
		return line != m.starts[i-1]+1
	}
	footer := m.ends[i-1] - 2
	if line == m.starts[i-1] || line >= footer {
		return true
	}
	empty := footer - 1 - len(errorRows(m.why(i-1), m.width))
	if _, sending := m.parts[i-1].(*pendingSend); sending {
		return line >= empty
	}
	row, _ := m.senderEnd(i - 1)
	return line-m.starts[i-1] < row || line == empty
}

// why is what a band says above its footer went wrong: why your message wasn't sent, or a subagent's turn failed.
func (m *model) why(part int) string {
	switch p := m.parts[part].(type) {
	case *pendingSend:
		if p.err != nil {
			return p.err.Error()
		}
	case *conversation.Item:
		if p.Kind == conversation.UserMessage && !yours(p) {
			_, _, why := senderWords(p, m.titleOf(p))
			return why
		}
	}
	return ""
}

// Your own messages and a failed turn's error show three rows at most, so a cut one's copy comes from the text itself,
// not from the rows: reaching the third row, even at its …, takes everything to the end. It returns the copied text and
// the last line it covered.
func (m *model) truncatedCopy(line int, from, to point) (string, int, bool) {
	text, first, shown, full, ok := m.cutText(line)
	if !ok {
		return "", 0, false
	}
	// The rows show tabs as spaces, so the offsets are counted in the expanded text and mapped back to the message's own.
	var runes []rune
	var origin []int
	for k, r := range []rune(text) {
		for _, e := range []rune(strings.ReplaceAll(string(r), "\t", "    ")) {
			runes = append(runes, e)
			origin = append(origin, k)
		}
	}
	third := first + userRows - 1
	last := min(to.line, third)
	starts, ok := rowStarts(runes, full[:userRows])
	if !ok {
		// Better too much than a copy that silently lacks what was cut.
		return text, last, true
	}
	offset := func(row, col int) int {
		return starts[row] + utf8.RuneCountInString(ansi.Truncate(full[row], max(col-bandEdge, 0), ""))
	}
	start, end := 0, len(runes)
	if from.line >= first {
		start = offset(from.line-first, from.col)
	}
	ellipsis := bandEdge + ansi.StringWidth(shown[userRows-1]) - 1
	if to.line < third || to.line == third && to.col < ellipsis {
		end = offset(to.line-first, to.col+1)
	}
	if start > end {
		return "", last, true
	}
	original := []rune(text)
	from0, to0 := len(original), len(original)
	if start < len(runes) {
		from0 = origin[start]
	}
	if end < len(runes) {
		to0 = origin[end]
	}
	return strings.TrimRight(string(original[from0:to0]), " "), last, true
}

// rowStarts is where each of a wrapped text's rows begins in it. Wrapping drops only the space it breaks at, so a row
// is at its first match past the row before.
func rowStarts(text []rune, rows []string) ([]int, bool) {
	var starts []int
	pos := 0
	for _, row := range rows {
		want := []rune(row)
		for !hasPrefix(text[pos:], want) {
			if pos == len(text) || !unicode.IsSpace(text[pos]) {
				return nil, false
			}
			pos++
		}
		starts = append(starts, pos)
		pos += len(want)
	}
	return starts, true
}

func hasPrefix(text, prefix []rune) bool {
	return len(text) >= len(prefix) && slices.Equal(text[:len(prefix)], prefix)
}

// The cut text whose rows hold the line, your own message's or a failed turn's error, with its first line and its rows
// as shown and in full.
func (m *model) cutText(line int) (text string, first int, shown, full []string, ok bool) {
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 || line >= m.ends[i-1] {
		return "", 0, nil, nil, false
	}
	first = m.starts[i-1] + 1
	switch p := m.parts[i-1].(type) {
	case *conversation.Item:
		switch {
		case p.Kind != conversation.UserMessage:
			return "", 0, nil, nil, false
		case yours(p):
			text = p.Text
		default:
			text = cleanError(m.why(i - 1))
			// Its three rows are above the footer and the bottom edge.
			first = m.ends[i-1] - 2 - userRows
		}
	case *pendingSend:
		text = p.text
	default:
		return "", 0, nil, nil, false
	}
	shown, full = bandLines(text, m.width)
	return text, first, shown, full, len(full) > userRows && line >= first && line < first+userRows
}

// A copy leaves out the cell after a band's text, and a one-row band's details.
func (m *model) copyTo(line, width int) int {
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 || line >= m.ends[i-1] || !isBand(m.parts[i-1]) {
		return width
	}
	if it, ok := m.parts[i-1].(*conversation.Item); ok && m.oneRow(i-1) {
		width -= ansi.StringWidth(m.styles.details(it))
	}
	return width - bandEdge
}

// Asking the drawn height, not whether the text fits, keeps a copy in step with what is on screen.
func (m *model) oneRow(part int) bool {
	return isBand(m.parts[part]) && m.ends[part]-m.starts[part] == oneRowBand
}

// The column a band's text starts in.
func (m *model) textCol(part int) int {
	if m.oneRow(part) {
		return gutter
	}
	return bandEdge
}

// The sender's name starts another session's message and wraps with it, over as many rows as the window needs. This
// finds where it ends: the row, counted from the message's first, its top edge, and the column. The wrap swallows the
// spaces it breaks at.
func (m *model) senderEnd(part int) (row, col int) {
	start := m.textCol(part)
	it, ok := m.parts[part].(*conversation.Item)
	if !ok || it.Kind != conversation.UserMessage || yours(it) {
		return 0, start
	}
	prefix, _, _ := senderWords(it, m.titleOf(it))
	if prefix == "" {
		return 0, start
	}
	pos := 0
	for r := 1; m.starts[part]+r < m.ends[part]; r++ {
		t := ansi.TruncateLeft(ansi.Strip(m.lines[m.starts[part]+r]), start, "")
		t = strings.TrimRight(strings.TrimSuffix(t, "█"), " ")
		j := 0
		for pos < len(prefix) && j < len(t) {
			want, n := utf8.DecodeRuneInString(prefix[pos:])
			if got, size := utf8.DecodeRuneInString(t[j:]); got == want {
				j += size
			} else if !wrapDrops(want) {
				return 0, start
			}
			pos += n
		}
		pos = len(prefix) - len(strings.TrimLeftFunc(prefix[pos:], wrapDrops))
		if pos == len(prefix) {
			for j < len(t) && t[j] == ' ' {
				j++
			}
			if j >= len(t) {
				return r + 1, start
			}
			return r, start + ansi.StringWidth(t[:j])
		}
	}
	return 0, start
}

// The spaces ansi.Wrap may break a line at, and then leaves out: all but the no-break space.
func wrapDrops(r rune) bool { return unicode.IsSpace(r) && r != '\u00a0' }

func (m *model) highlight(lines []string) []string {
	if !m.sel.shown {
		return lines
	}
	from, to := m.sel.span()
	lines = append([]string(nil), lines...)
	for i := max(0, from.line); i <= to.line && i < len(lines); i++ {
		width := ansi.StringWidth(lines[i])
		left, right := 0, width
		if i == from.line {
			left = min(from.col, width)
		}
		if i == to.line {
			right = min(width, to.col+1)
		}
		if left >= right {
			continue
		}
		line := lines[i]
		lines[i] = ansi.Truncate(line, left, "") + "\x1b[m" + colored.selected(ansi.Strip(ansi.Cut(line, left, right))) + ansi.TruncateLeft(line, right, "")
	}
	return lines
}
