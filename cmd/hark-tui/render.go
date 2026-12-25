package main

import (
	"fmt"
	"image"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client/conversation"
)

// A Nerd Font icon is drawn with two spaces after it, so kitty can spread it over two cells, and the text starts in
// column 5 whatever the icon. Every row of every entry keeps to that but messages' and the agent's replies', which
// have a margin of bandEdge.
const (
	headlineLines = 3
	gutter        = 4

	bandIcon = "\uf415"
	// The cell on each side of a band's text, where it is filled, and of a reply's.
	bandEdge = 1
	// The empty row, then the footer.
	bandFoot = 2
	// A short message is one row between the edges, its details at least footGap after its text.
	oneRowBand = 3
	footGap    = 2
	// The rows of a title bar between a band's top edge and its text, and the cells between the name and the text
	// when they share a row.
	titleRows = 2
	labelGap  = 2

	okGlyph      = "\uf00c"
	failGlyph    = "\uf00d"
	runningGlyph = "\uee06"
	foldedGlyph  = "\uf489"
	doneGlyph    = "\uf11e"
	stoppedGlyph = "\uf06a"
	failedGlyph  = "\uf530"
	contextGlyph = "\uf021"
)

type paint func(...string) string

type styles struct {
	bash, dim, failed, warning, succeeded, selected, status paint
	theme                                                   *theme
	clock                                                   clock
	cell                                                    cellSize
	ansi                                                    bool
	// message is set to render a message's Markdown rather than a reply's.
	message bool
}

var (
	colored = newStyles(&defaultTheme)
	plain   = styles{status: join, bash: join, dim: join, failed: join, warning: join, succeeded: join, selected: join, theme: &defaultTheme}
)

func newStyles(t *theme) styles {
	return styles{
		status:    look(t.status).style().Render,
		bash:      t.bash.style().Render,
		dim:       t.dim.style().Render,
		failed:    t.failure.style().Render,
		warning:   t.warning.style().Render,
		succeeded: t.success.style().Render,
		selected:  t.selected.style().Render,
		theme:     t,
		clock:     clock{defaultTimeFormat, time.Local},
		ansi:      true,
	}
}

// A marker is a blank column, the icon and two spaces; the plain style keeps its one-cell mark and a space.
func (s styles) marker(glyph, plainMark string) string {
	return s.markerIn(func(a ...string) string { return strings.Join(a, "") }, glyph, plainMark)
}

func (s styles) markerIn(p paint, glyph, plainMark string) string {
	if s.ansi {
		return " " + p(glyph) + "  "
	}
	return p(plainMark) + " "
}

// The indent of the lines under a marker.
func (s styles) pad() string {
	return strings.Repeat(" ", ansi.StringWidth(s.marker("·", "·")))
}

func join(s ...string) string { return strings.Join(s, " ") }

func (s styles) render(it *conversation.Item, width int) string {
	return s.draw(it, width, nil, "")
}

func (s styles) draw(it *conversation.Item, width int, cache *blockCache, title string) string {
	return joined(s.rows(it, width, cache, title))
}

// title is the sender's, for a message from another session, or the original's, for where a fork begins; "" when it isn't known.
func (s styles) rows(it *conversation.Item, width int, cache *blockCache, title string) []row {
	switch it.Kind {
	case conversation.UserMessage:
		if s.ansi {
			return s.messageBand(it, width, cache, title)
		}
		text := senderText(it, title)
		if yours(it) {
			text = "you: " + userText(it)
		}
		return wrapped(text, width, proseRow)
	case conversation.AssistantText:
		// The plain style keeps a mark, which is all that tells a reply from the rest there.
		left, right := "● ", 0
		if s.ansi {
			left, right = strings.Repeat(" ", bandEdge), bandEdge
		}
		return hang(left, s.markdown(it.Text, narrow(width, ansi.StringWidth(left)+right), cache))
	case conversation.BashCall:
		if it.Folded > 0 {
			return s.single(s.dim, foldedGlyph, "≡", fmt.Sprintf("Ran %d commands", it.Folded))
		}
		return s.bashCall(it, width)
	case conversation.TurnEnd:
		switch it.Reason {
		case "completed":
			return s.single(s.dim, doneGlyph, "·", s.turnWords(it))
		case "interrupted":
			return s.single(s.dim, stoppedGlyph, "·", s.turnWords(it))
		default:
			lines := s.marked(s.failed, failedGlyph, "✗", s.turnWords(it), width)
			for _, err := range it.Errors {
				for _, part := range indent(s.pad(), err, width) {
					part.text = s.failed(part.text)
					lines = append(lines, part)
				}
			}
			return lines
		}
	case conversation.ContextChanged:
		return s.marked(s.dim, contextGlyph, "↻", it.Text, width)
	default:
		text := it.Text
		if it.Kind == conversation.Forked && title != "" {
			text = `forked here from session "` + title + `"`
		}
		return s.marked(s.dim, "·", "·", text, width)
	}
}

func (s styles) single(p paint, glyph, plainMark, text string) []row {
	n := ansi.StringWidth(s.pad())
	return []row{{text: p(s.marker(glyph, plainMark) + text), kind: lineRow, first: true, left: n, start: n}}
}

func (s styles) marked(p paint, glyph, plainMark, text string, width int) []row {
	rows := indent(s.pad(), text, width)
	for i := range rows {
		if i == 0 {
			rows[i].text = s.marker(glyph, plainMark) + strings.TrimPrefix(rows[i].text, s.pad())
		}
		rows[i].text = p(rows[i].text)
	}
	return rows
}

func yours(it *conversation.Item) bool { return conversation.Sender(it.From) == "you" }

// A message from another session or a schedule is a band like yours, told apart by its colours and its icon. It shows in full, apart from
// its sender's name, and yours three rows at most: they matter less than the replies they'd push off the screen. Both
// show their Markdown rendered. A notice is a plain sentence that has no name.
func (s styles) messageBand(it *conversation.Item, width int, cache *blockCache, title string) []row {
	_, thumbs := s.cell.boxes(shapes(it.Images), width)
	if yours(it) {
		look := s.theme.you
		if it.Queued {
			look = s.theme.youQueued
		}
		return band(s.messageText(it.Text, width, cache, look, userRows), bandIcon, s.details(it), nil, width, look, thumbs)
	}
	look := s.theme.other
	if it.Queued {
		look = s.theme.otherQueued
	}
	sender, text, why := senderWords(it, title)
	// A message sent from standard input ends in a newline, which would be a second empty row.
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	var words bandText
	if sender == "" {
		words.rows = literalRows(text, width, proseRow)
	} else {
		words = s.messageText(text, width, cache, look, 0)
		words.sender = sender
	}
	return band(words, noticeIcon, s.details(it), errorRows(why, width), width, look, thumbs)
}

// messageText is a message's Markdown as a band's rows, on its colours: yours with the most rows it may have, of which
// the last then ends in …, or another session's, which shows in full, with 0.
func (s styles) messageText(text string, width int, cache *blockCache, c bandLook, most int) bandText {
	if cache == nil {
		cache = &blockCache{}
	}
	if cache.marks != c.marks {
		cache.marks, cache.blocks = c.marks, nil
	}
	// An escape or another control character would break the band's colours or its width. Each line is stripped by
	// itself, as an escape sequence with no end would take every line after it.
	source := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range source {
		source[i] = expandTabs(strings.Map(func(r rune) rune {
			if r == '\t' {
				return r
			}
			return blankControl(r)
		}, ansi.Strip(line)))
	}
	text = strings.Join(source, "\n")
	inner := bandInner(width)
	s.theme, s.message = s.theme.marked(c.marks), true
	drawn := s.markdown(text, inner, cache)
	// Such as an empty code block alone, which would leave nothing of the message.
	if len(drawn) == 0 {
		drawn = wrapped(text, inner, proseRow)
	}
	var out bandText
	for _, whole := range drawn {
		parts := []row{whole}
		if ansi.StringWidth(whole.text) > inner {
			parts = whole.broken(inner)
		}
		for _, r := range parts {
			r.text = ansi.Truncate(r.text, inner, "")
			out.tall = out.tall || r.code
			out.rows = append(out.rows, r)
		}
	}
	if most > 0 {
		out.rows = cutRows(out.rows, width)
	}
	on := look{fg: c.text, bg: c.fill}.sgr()
	for i := range out.rows {
		// Every reset in the Markdown would otherwise end the band's colours too.
		out.rows[i].text = on + strings.ReplaceAll(out.rows[i].text, ansi.ResetStyle, ansi.ResetStyle+on) + ansi.ResetStyle
	}
	return out
}

// The details say when the message was received, and what the turn a notice tells of took, as a turn's end line does.
func (s styles) details(it *conversation.Item) string {
	n, _ := notice(it, "")
	elapsed, _, in, out := metrics(n.spent)
	return dotted(s.stamp(it.Queued, it.At), elapsed, strings.TrimSpace(in+" "+out))
}

func (s styles) stamp(queued bool, at time.Time) string {
	var state string
	if queued {
		state = "queued"
	}
	return dotted(state, s.clock.stamp(at))
}

func (s styles) bashCall(it *conversation.Item, width int) []row {
	shown, more := head(it.Description, headlineLines)
	if len(shown) == 0 {
		shown = []string{""}
	}
	prefix := s.pad()
	n := ansi.StringWidth(prefix)
	var lines []row
	for i, line := range shown {
		for j, part := range indent(prefix, line, width) {
			if i == 0 && j == 0 {
				part.text = s.callMarker(it) + s.bash(strings.TrimPrefix(part.text, prefix))
			} else {
				part.text = s.bash(part.text)
			}
			part.first = i == 0 && j == 0
			lines = append(lines, part)
		}
	}
	if more > 0 {
		lines = append(lines, row{text: s.dim(prefix + fmt.Sprintf("… %d more lines", more)), kind: lineRow, first: true, left: n, start: n})
	}
	var out []row
	for _, line := range lines {
		if width <= 0 || ansi.StringWidth(line.text) <= width {
			out = append(out, line)
			continue
		}
		out = append(out, wrapped(line.text, width, lineRow)...)
	}
	return out
}

// Every marker is as wide as the text's indent, so a call's layout doesn't move when it finishes.
func (s styles) callMarker(it *conversation.Item) string {
	switch {
	case !it.Done:
		return s.markerIn(s.bash, runningGlyph, "⠋")
	case it.Unfinished || it.ExitCode != 0:
		return s.markerIn(s.failed, failGlyph, "✗")
	default:
		return s.markerIn(s.succeeded, okGlyph, "✓")
	}
}

func indent(prefix, line string, width int) []row {
	n := ansi.StringWidth(prefix)
	rows := wrapped(line, narrow(width, n), lineRow)
	for i := range rows {
		if i > 0 {
			prefix = strings.Repeat(" ", n)
		}
		rows[i].text = prefix + rows[i].text
		rows[i] = rows[i].shifted(n)
	}
	return rows
}

func head(text string, n int) ([]string, int) {
	text = strings.Trim(text, "\n")
	if text == "" {
		return nil, 0
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= n {
		return lines, 0
	}
	return lines[:n], len(lines) - n
}

func hang(marker string, lines []row) []row {
	if len(lines) == 0 {
		lines = []row{{}}
	}
	n := ansi.StringWidth(marker)
	indent := strings.Repeat(" ", n)
	for i := range lines {
		if i == 0 {
			lines[i].text = marker + lines[i].text
		} else if lines[i].text != "" {
			lines[i].text = indent + lines[i].text
		}
		lines[i] = lines[i].shifted(n)
	}
	return lines
}

func wrap(text string, width int) string {
	if width <= 0 {
		return text
	}
	return ansi.Wrap(text, width, "")
}

func pendingText(p *pendingSend) string {
	if p.err != nil {
		return p.text + " (not sent: " + p.err.Error() + ")"
	}
	return p.text + " (sending…)"
}

func pendingLine(s styles, p *pendingSend, queued bool, width int) string {
	return joined(pendingRows(s, p, queued, width))
}

// queued is whether the message will be queued when it arrives.
func pendingRows(s styles, p *pendingSend, queued bool, width int) []row {
	if !s.ansi {
		text := "you: " + pendingText(p)
		return wrapped(text, width, proseRow)
	}
	if p.err != nil {
		problem := errorRows(p.err.Error(), width)
		for i := range problem {
			problem[i].kind = hiddenRow
		}
		return band(s.messageText(p.text, width, nil, s.theme.unsent, userRows), bandIcon, "not sent", problem, width, s.theme.unsent, 0)
	}
	// Blanks as wide as the details it will show once it arrives keep its height from changing then, but for pictures.
	blank := strings.Repeat(" ", ansi.StringWidth(s.stamp(queued, p.sentAt)))
	return band(s.messageText(p.text, width, nil, s.theme.youQueued, userRows), workingFrames[0], blank, nil, width, s.theme.youQueued, 0)
}

const userRows = 3

func bandInner(width int) int { return max(width, 2*bandEdge+1) - 2*bandEdge }

// The rows of why something failed, cut like your own text.
func errorRows(why string, width int) []row {
	why = cleanError(why)
	if why == "" {
		return nil
	}
	return cutRows(literalRows(why, width, lineRow), width)
}

func blankControl(r rune) rune {
	if unicode.IsControl(r) {
		return ' '
	}
	return r
}

// An error can hold anything, such as a server's escape codes, so only what can't break the block is kept.
func cleanError(why string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, ansi.Strip(why)))
}

// bandText is what a band says above its footer, but for why something failed.
type bandText struct {
	// sender is the name of the session or schedule that sent it, or "" for your message and a notice.
	sender string
	rows   []row
	// tall keeps the rows from sharing one with the details, however short they are, as a code block does.
	tall bool
}

// A band is a full-width block: a row of ▅, the text between two columns of █, thumbs rows for its pictures, an empty
// row, the rows of problem, a footer of the icon and the details, then a row of ▀. When it all fits, and it has no
// pictures or problem, one row holds the icon, the text and, at the right, the details. The text sits on the band's own
// colour, so the block reads as one piece.
// A sender's name is on the darker title colour. Above the text it is a bar of one row, cut to fit: the ▅ takes its
// colour, and a row of ▄ parts it from the text, its lower half in the text's colour. In one row the
// title colour is a block at the band's left, on all its rows, from the edge to a cell after the name.
// The icon is followed by a space in its own colours: kitty draws a Private Use Area glyph two cells wide when a plain
// space follows it, so the icon spreads over the cell, which looks the same elsewhere.
func band(t bandText, icon, details string, problem []row, width int, c bandLook, thumbs int) []row {
	width = max(width, 2*bandEdge+1)
	edge := lipgloss.NewStyle().Foreground(c.fill).Render
	dim := lipgloss.NewStyle().Foreground(c.icon).Background(c.fill).Render
	body := lipgloss.NewStyle().Foreground(c.text).Background(c.fill).Render
	wrong := lipgloss.NewStyle().Foreground(c.problem).Background(c.fill).Render
	solid := edge("█")
	inner := bandInner(width)
	fill := func(paint func(...string) string, text string) string {
		return solid + paint(text) + body(strings.Repeat(" ", max(0, inner-ansi.StringWidth(text)))) + solid
	}
	hidden := func(text string) row { return row{text: text, kind: hiddenRow} }
	top, bottom := hidden(edge(strings.Repeat("▅", width))), hidden(edge(strings.Repeat("▀", width)))
	oneTop, oneLeft, oneBottom := top, solid, bottom
	lead, leadWidth := dim(icon+"  "), ansi.StringWidth(icon+"  ")
	lines := []row{top}
	if t.sender != "" {
		shade := lipgloss.NewStyle().Foreground(c.title).Render
		name := lipgloss.NewStyle().Foreground(c.text).Background(c.title).Render
		lead = lipgloss.NewStyle().Foreground(c.icon).Background(c.title).Render(icon+" ") + name(" "+t.sender+" ") + body(" ")
		leadWidth += ansi.StringWidth(t.sender) + labelGap
		block := min(bandEdge+leadWidth-1, width)
		split := func(mark string) row {
			return hidden(shade(strings.Repeat(mark, block)) + edge(strings.Repeat(mark, width-block)))
		}
		oneTop, oneLeft, oneBottom = split("▅"), shade("█"), split("▀")
		short := ansi.Truncate(t.sender, inner, "…")
		lines = []row{
			hidden(shade(strings.Repeat("▅", width))),
			hidden(shade("█") + name(short+strings.Repeat(" ", max(0, inner-ansi.StringWidth(short)))) + shade("█")),
			hidden(lipgloss.NewStyle().Foreground(c.fill).Background(c.title).Render(strings.Repeat("▄", width))),
		}
	}
	space := inner - leadWidth - ansi.StringWidth(t.rows[0].text+details)
	if len(t.rows) == 1 && !t.tall && len(problem) == 0 && thumbs == 0 && space >= footGap {
		only := t.rows[0].shifted(bandEdge + leadWidth)
		only.margin += space + ansi.StringWidth(details) + bandEdge
		only.text = oneLeft + lead + body(only.text) + body(strings.Repeat(" ", space)) + dim(details) + solid
		return []row{oneTop, only, oneBottom}
	}
	add := func(rows []row, paint func(...string) string) {
		for _, r := range rows {
			r.margin += max(0, inner-ansi.StringWidth(r.text)) + bandEdge
			r.text = fill(paint, r.text)
			lines = append(lines, r.shifted(bandEdge))
		}
	}
	add(t.rows, body)
	for range thumbs {
		lines = append(lines, hidden(fill(body, "")))
	}
	lines = append(lines, hidden(fill(body, "")))
	add(problem, wrong)
	footer := ansi.Truncate(icon+"  "+strings.TrimRight(details, " "), inner, "…")
	return append(lines, hidden(fill(dim, footer)), bottom)
}

// thumbsAt is where a message's thumbnails are in its text drawn at width: the first one's row, below the empty
// one, and each one's box, its rows counted from there. A band's are above its empty row and footer.
func (s styles) thumbsAt(it *conversation.Item, text string, width int) (row int, boxes []image.Rectangle, ok bool) {
	if !s.ansi || it.Kind != conversation.UserMessage || len(it.Images) == 0 {
		return 0, nil, false
	}
	boxes, band := s.cell.boxes(shapes(it.Images), width)
	rows := strings.Count(text, "\n") + 1
	return rows - 1 - bandFoot - band + thumbGap, boxes, true
}
