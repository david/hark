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
		if text, last, ok := m.ownCopy(i, from, to); ok {
			lines = append(lines, text)
			i = last
			continue
		}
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
	it, ok := m.parts[i-1].(*conversation.Item)
	if isBand(m.parts[i-1]) {
		if m.oneRow(i - 1) {
			if sender := m.sender(i - 1); sender != "" {
				return gutter + ansi.StringWidth(sender) + labelGap
			}
			return gutter
		}
	} else if !ok || it.Kind != conversation.AssistantText {
		return gutter
	}
	from := bandEdge
	if ok {
		if r := m.renders[it]; r != nil {
			if _, code := slices.BinarySearch(r.blocks.code, line-m.starts[i-1]); code {
				from += codeShift
			}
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

// A copy leaves out a band's edge rows, empty row and footer, why your message wasn't sent, the title bar of another
// session's message and the row below it, and the rows its thumbnails cover, with the empty ones between them.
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
	return line == empty || line <= m.starts[i-1]+titleRows && m.sender(i-1) != ""
}

// sender is the name a band shows apart from its message: "" for yours and a notice.
func (m *model) sender(part int) string {
	it, ok := m.parts[part].(*conversation.Item)
	if !ok || it.Kind != conversation.UserMessage || yours(it) {
		return ""
	}
	sender, _, _ := senderWords(it, m.titleOf(it))
	return sender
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

// Your own message shows as rendered Markdown, cut to three rows, but copies as you typed it: the selected cells are
// found in its text. Reaching the … of a cut one takes everything to the end. It returns the copied text and the last
// line it covered.
func (m *model) ownCopy(line int, from, to point) (string, int, bool) {
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 || line >= m.ends[i-1] {
		return "", 0, false
	}
	var text string
	switch p := m.parts[i-1].(type) {
	case *conversation.Item:
		if p.Kind != conversation.UserMessage || !yours(p) {
			return "", 0, false
		}
		text = p.Text
	case *pendingSend:
		text = p.text
	default:
		return "", 0, false
	}
	shown := m.styles.messageText(text, m.width, nil, m.styles.theme.you, userRows)
	first, last := m.starts[i-1]+1, m.starts[i-1]+len(shown.rows)
	if line < first || line > last {
		return "", 0, false
	}
	left := bandEdge
	if m.oneRow(i - 1) {
		left = gutter
	}
	// The drawn runes but for spaces, of which those in [a, b) are selected.
	var drawn []rune
	a, b := 0, 0
	reached, indented := false, false
	for k, row := range shown.rows {
		row = ansi.Strip(row)
		if shown.cut && first+k == last {
			reached = to.line > last || to.line == last && to.col >= left+ansi.StringWidth(row)-1
			row = strings.TrimSuffix(row, "…")
		}
		before := func(col int) int { return len(drawn) + len(unspacedRunes(ansi.Truncate(row, max(col-left, 0), ""))) }
		if from.line == first+k {
			a = before(from.col)
			indent := len(row) - len(strings.TrimLeft(row, " "))
			indented = indent > 0 && from.col-left >= indent
		}
		if to.line == first+k {
			b = before(to.col + 1)
		}
		drawn = append(drawn, unspacedRunes(row)...)
	}
	if to.line > last {
		b = len(drawn)
	}
	toEnd := reached || !shown.cut && b == len(drawn) && a < b
	if a == 0 && toEnd {
		return strings.TrimRight(text, " "), min(to.line, last), true
	}
	return typed(text, drawn, a, b, indented, shown.cut, reached), min(to.line, last), true
}

func unspacedRunes(s string) []rune {
	return slices.DeleteFunc([]rune(s), unicode.IsSpace)
}

// typed is the part of a text that shows as drawn[a:b], of which the text has more when it is cut, or from a on to the
// text's end. The start of a line comes with the Markdown before it, but not with its indentation when the selection
// started past that, and a whole line comes with the Markdown after it too.
func typed(text string, drawn []rune, a, b int, indented, cut, toEnd bool) string {
	if a >= b && !toEnd {
		return ""
	}
	at := align(drawn, text)
	found := func(i int) bool { return i >= 0 }
	// The last found before a, where the selection's text starts after, and the first from b, where it ends before.
	prev, next := -1, -1
	for _, i := range slices.Backward(at[:a]) {
		if found(i) {
			prev = i
			break
		}
	}
	if j := slices.IndexFunc(at[max(a, b):], found); j >= 0 {
		next = at[max(a, b)+j]
	}
	start, end := -1, -1
	for _, i := range at[a:max(a, b)] {
		if found(i) {
			if start < 0 {
				start = i
			}
			_, size := utf8.DecodeRuneInString(text[i:])
			end = i + size
		}
	}
	after := 0
	if prev >= 0 {
		_, size := utf8.DecodeRuneInString(text[prev:])
		after = prev + size
	}
	switch {
	case start < 0 && !toEnd:
		return ""
	case start < 0:
		return strings.Trim(text[after:], " \n")
	case a == 0:
		start = 0
	case strings.Contains(text[after:start], "\n"):
		if line := strings.LastIndexByte(text[:start], '\n') + 1; !indented || strings.TrimSpace(text[line:start]) != "" {
			start = line
		}
	}
	switch {
	case toEnd:
		end = len(text)
	case prev <= strings.LastIndexByte(text[:end], '\n') && (next < 0 && !cut || next >= 0 && strings.Contains(text[end:next], "\n")):
		if n := strings.IndexByte(text[end:], '\n'); n >= 0 {
			end += n
		} else {
			end = len(text)
		}
	}
	start, end = paired(text, start, end)
	return strings.TrimRight(text[start:end], " ")
}

// A part of a text that holds one of a pair of Markdown's marks beside one of its ends takes the other one too.
func paired(text string, start, end int) (int, int) {
	mirrored := func(marks string) string {
		b := []byte(marks)
		slices.Reverse(b)
		return strings.NewReplacer("[", "]", "]", "[").Replace(string(b))
	}
	part := text[start:end]
	if open := text[len(strings.TrimRight(text[:start], "*_~`[")):start]; open != "" && strings.Contains(part, mirrored(open)) {
		start -= len(open)
	}
	if closing := text[end : len(text)-len(strings.TrimLeft(text[end:], "*_~`]"))]; closing != "" && strings.Contains(part, mirrored(closing)) {
		end += len(closing)
	}
	return start, end
}

// align finds where each drawn rune is in a text, spaces aside, or -1 for one that the Markdown added, such as a bullet.
// Of the ways to match them it takes one that finds the most, in the longest runs, the earliest of those.
func align(drawn []rune, text string) []int {
	// What is drawn is at the text's start, so a long paste needn't be searched to its end.
	limit := 8*len(drawn) + 1000
	var source []rune
	var offset []int
	for i, r := range text {
		if !unicode.IsSpace(r) && len(source) < limit {
			source, offset = append(source, r), append(offset, i)
		}
	}
	n, m := len(drawn), len(source)
	// More than all the runs can add, so a rune found always counts for more.
	const one = int32(1 << 16)
	best := make([]int32, (n+1)*(m+1)*2)
	cell := func(i, j int, run int32) int { return (i*(m+1)+j)*2 + int(run) }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			for run := range int32(2) {
				score := max(best[cell(i+1, j, 0)], best[cell(i, j+1, 0)])
				if drawn[i] == source[j] {
					score = max(score, one+run+best[cell(i+1, j+1, 1)])
				}
				best[cell(i, j, run)] = score
			}
		}
	}
	at := slices.Repeat([]int{-1}, n)
	for i, j, run := 0, 0, int32(0); i < n && j < m; {
		switch {
		case drawn[i] == source[j] && best[cell(i, j, run)] == one+run+best[cell(i+1, j+1, 1)]:
			at[i] = offset[j]
			i, j, run = i+1, j+1, 1
		case best[cell(i, j+1, 0)] > best[cell(i+1, j, 0)]:
			j, run = j+1, 0
		default:
			i, run = i+1, 0
		}
	}
	return at
}

// A failed turn's error shows three rows at most, so a cut one's copy comes from the text itself, not from the rows:
// reaching the third row, even at its …, takes everything to the end. It returns the copied text and the last line it
// covered.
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

// The error whose cut rows hold the line, with its first line and its rows as shown and in full.
func (m *model) cutText(line int) (text string, first int, shown, full []string, ok bool) {
	i, _ := slices.BinarySearch(m.starts, line+1)
	if i == 0 || line >= m.ends[i-1] {
		return "", 0, nil, nil, false
	}
	if p, isItem := m.parts[i-1].(*conversation.Item); !isItem || p.Kind != conversation.UserMessage || yours(p) {
		return "", 0, nil, nil, false
	}
	text = cleanError(m.why(i - 1))
	// Its three rows are above the footer and the bottom edge.
	first = m.ends[i-1] - 2 - userRows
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
