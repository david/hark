package main

import (
	"fmt"
	"image"
	"slices"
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

// title is the sender's, for a message from another session; "" when it isn't known.
func (s styles) draw(it *conversation.Item, width int, cache *blockCache, title string) string {
	switch it.Kind {
	case conversation.UserMessage:
		if s.ansi {
			return s.messageBand(it, width, title)
		}
		if yours(it) {
			return wrap("you: "+userText(it), width)
		}
		return wrap(senderText(it, title), width)
	case conversation.AssistantText:
		// The plain style keeps a mark, which is all that tells a reply from the rest there.
		left, right := "● ", 0
		if s.ansi {
			left, right = strings.Repeat(" ", bandEdge), bandEdge
		}
		return hang(left, s.markdown(it.Text, narrow(width, ansi.StringWidth(left)+right), cache))
	case conversation.BashCall:
		if it.Folded > 0 {
			return s.dim(s.marker(foldedGlyph, "≡") + fmt.Sprintf("Ran %d commands", it.Folded))
		}
		return s.bashCall(it, width)
	case conversation.TurnEnd:
		switch it.Reason {
		case "completed":
			return s.dim(s.marker(doneGlyph, "·") + s.turnWords(it))
		case "interrupted":
			return s.dim(s.marker(stoppedGlyph, "·") + s.turnWords(it))
		default:
			header := indent(s.pad(), s.turnWords(it), width)
			lines := []string{s.failed(s.marker(failedGlyph, "✗") + strings.TrimPrefix(header[0], s.pad()))}
			for _, part := range header[1:] {
				lines = append(lines, s.failed(part))
			}
			for _, err := range it.Errors {
				for _, part := range indent(s.pad(), err, width) {
					lines = append(lines, s.failed(part))
				}
			}
			return strings.Join(lines, "\n")
		}
	case conversation.ContextChanged:
		parts := indent(s.pad(), it.Text, width)
		lines := []string{s.dim(s.marker(contextGlyph, "↻") + strings.TrimPrefix(parts[0], s.pad()))}
		for _, part := range parts[1:] {
			lines = append(lines, s.dim(part))
		}
		return strings.Join(lines, "\n")
	default:
		parts := indent(s.pad(), it.Text, width)
		lines := []string{s.dim(s.marker("·", "·") + strings.TrimPrefix(parts[0], s.pad()))}
		for _, part := range parts[1:] {
			lines = append(lines, s.dim(part))
		}
		return strings.Join(lines, "\n")
	}
}

func yours(it *conversation.Item) bool { return conversation.Sender(it.From) == "you" }

// Another session's message is a band like yours, told apart by its colours and its icon. It shows in full.
func (s styles) messageBand(it *conversation.Item, width int, title string) string {
	look, icon := s.theme.you, bandIcon
	if it.Queued {
		look = s.theme.youQueued
	}
	rows, _ := bandLines(it.Text, width)
	var problem []string
	var spent conversation.Metrics
	if !yours(it) {
		look, icon = s.theme.other, noticeIcon
		if it.Queued {
			look = s.theme.otherQueued
		}
		n, _ := notice(it, title)
		spent = n.spent
		prefix, text, why := senderWords(it, title)
		// A message sent from standard input ends in a newline, which would be a second empty row.
		_, rows = bandLines(prefix+strings.TrimRightFunc(text, unicode.IsSpace), width)
		problem = errorRows(why, width)
	}
	_, thumbs := s.cell.boxes(shapes(it.Images), width)
	return band(rows, s.footer(icon, it, spent), problem, width, look, thumbs)
}

// The footer says when the message was received, and what the turn a notice tells of took, as a turn's end line does.
func (s styles) footer(icon string, it *conversation.Item, spent conversation.Metrics) string {
	var queued string
	if it.Queued {
		queued = "queued"
	}
	elapsed, _, in, out := metrics(spent)
	return icon + "  " + dotted(queued, s.clock.stamp(it.At), elapsed, strings.TrimSpace(in+" "+out))
}

func (s styles) bashCall(it *conversation.Item, width int) string {
	shown, more := head(it.Description, headlineLines)
	if len(shown) == 0 {
		shown = []string{""}
	}
	prefix := s.pad()
	var lines []string
	for i, line := range shown {
		for j, part := range indent(prefix, line, width) {
			if i == 0 && j == 0 {
				lines = append(lines, s.callMarker(it)+s.bash(strings.TrimPrefix(part, prefix)))
			} else {
				lines = append(lines, s.bash(part))
			}
		}
	}
	if more > 0 {
		lines = append(lines, s.dim(prefix+fmt.Sprintf("… %d more lines", more)))
	}
	return wrap(strings.Join(lines, "\n"), width)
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

func indent(prefix, line string, width int) []string {
	n := ansi.StringWidth(prefix)
	parts := strings.Split(wrap(line, narrow(width, n)), "\n")
	for i := range parts {
		if i == 0 {
			parts[i] = prefix + parts[i]
		} else {
			parts[i] = strings.Repeat(" ", n) + parts[i]
		}
	}
	return parts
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

func hang(marker string, lines []string) string {
	if len(lines) == 0 {
		lines = []string{""}
	}
	indent := strings.Repeat(" ", ansi.StringWidth(marker))
	for i := range lines {
		if i == 0 {
			lines[i] = marker + lines[i]
		} else if lines[i] != "" {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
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

func pendingLine(s styles, p *pendingSend, width int) string {
	if !s.ansi {
		return wrap("you: "+pendingText(p), width)
	}
	if p.err != nil {
		rows, _ := bandLines(p.text, width)
		return band(rows, bandIcon+"  not sent", errorRows(p.err.Error(), width), width, s.theme.unsent, 0)
	}
	// The spaces are the icon's, so that it spreads over them like the user's.
	rows, _ := bandLines(p.text, width)
	return band(rows, workingFrames[0]+"  ", nil, width, s.theme.youQueued, 0)
}

const userRows = 3

func bandInner(width int) int { return max(width, 2*bandEdge+1) - 2*bandEdge }

// The wrapped rows of a band's text, and what shows of them: your own messages get three rows, the third ending in …,
// because they matter less than the replies they'd push off the screen. selection.go copies the whole text.
func bandLines(text string, width int) (shown, full []string) {
	inner := bandInner(width)
	full = strings.Split(wrap(strings.ReplaceAll(text, "\t", "    "), inner), "\n")
	if len(full) <= userRows {
		return full, full
	}
	shown = slices.Clone(full[:userRows])
	shown[userRows-1] = ansi.Truncate(shown[userRows-1], inner-1, "") + "…"
	return shown, full
}

// The rows of why something failed, cut like your own text.
func errorRows(why string, width int) []string {
	why = cleanError(why)
	if why == "" {
		return nil
	}
	rows, _ := bandLines(why, width)
	return rows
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

// A band is a full-width block: a row of ▅, the text between two columns of █, thumbs rows for its pictures, an empty
// row, the rows of problem, a footer, then a row of ▀. The text sits on the band's own colour, so the block reads as
// one piece. selection.go skips the edge rows, the empty row, the footer and the columns of █ when it copies, and the
// rows of problem when they say why your message wasn't sent.
// The icon is followed by spaces in its own colours: kitty draws a Private Use Area glyph two cells wide when a plain
// space follows it, so the icon spreads over the cell, which looks the same elsewhere.
func band(text []string, foot string, problem []string, width int, c bandLook, thumbs int) string {
	width = max(width, 2*bandEdge+1)
	edge := lipgloss.NewStyle().Foreground(c.fill).Render
	icon := lipgloss.NewStyle().Foreground(c.icon).Background(c.fill).Render
	body := lipgloss.NewStyle().Foreground(c.text).Background(c.fill).Render
	wrong := lipgloss.NewStyle().Foreground(c.problem).Background(c.fill).Render
	solid := edge("█")
	inner := bandInner(width)
	row := func(paint func(...string) string, text string) string {
		return solid + paint(text) + body(strings.Repeat(" ", max(0, inner-ansi.StringWidth(text)))) + solid
	}
	lines := []string{edge(strings.Repeat("▅", width))}
	for _, line := range text {
		lines = append(lines, row(body, line))
	}
	for range thumbs {
		lines = append(lines, row(body, ""))
	}
	lines = append(lines, row(body, ""))
	for _, line := range problem {
		lines = append(lines, row(wrong, line))
	}
	footer := ansi.Truncate(foot, inner, "…")
	return strings.Join(append(lines, row(icon, footer), edge(strings.Repeat("▀", width))), "\n")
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
