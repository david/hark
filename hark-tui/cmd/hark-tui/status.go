package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

const noticeFor = 4 * time.Second

type noticeExpired int

// The bottom row is a stack of areas: only the topmost with something to show is drawn, and it has the whole row. The
// status bar is the lowest, and these cover it.
type area struct{ text, drawn string }

func (m *model) covering() area {
	for _, a := range []area{
		{m.menu.String(), m.menu.draw(colored.status, look(defaultTheme.menuKey).style().Render)},
		{m.notice, colored.status(m.notice)},
	} {
		if a.text != "" {
			return a
		}
	}
	return area{}
}

// A segment is an item of the status bar. Its paint, if any, colours it once it fits.
type segment struct {
	text  string
	rank  int
	paint paint
	right bool
}

// Segments are placed in rank order, so a narrow bar drops the session's ID first, then the worker count, the model and
// the context gauge, and only then cuts the others.
const (
	contextRank = 3
	modelRank   = 4
	workersRank = 5
	idRank      = 6
	minCut      = 8
	groupGap    = 3
)

// Material Design's robot and identifier in Nerd Fonts.
const (
	workersIcon = "\U000F06A9"
	idIcon      = "\U000F0EFE"
)

func (m *model) say(text string) tea.Cmd {
	m.noticeID++
	m.notice = text
	id := m.noticeID
	return tea.Tick(m.noticeFor, func(time.Time) tea.Msg { return noticeExpired(id) })
}

func (m *model) holdNotice(text string) {
	m.noticeID++
	m.notice = text
}

func (m *model) expire(msg noticeExpired) {
	if int(msg) == m.noticeID {
		m.notice = ""
	}
}

func (m *model) segments(drawn bool, width int) []segment {
	var segments []segment
	if m.isNew() {
		segments = append(segments, segment{text: "new session"})
	} else {
		segments = append(segments, m.idSegment(drawn))
	}
	// Idle and running show nothing: idle is the usual state, and the Working… row shows a turn is live.
	if status := m.conv.Status(); status != conversation.Idle && status != conversation.Running {
		segments = append(segments, segment{text: string(status)})
	}
	if m.conn != "" {
		segments = append(segments, segment{text: m.conn, rank: 2})
	}
	if m.edges() == 0 {
		if text, fresh := m.scrollLabel(width); text != "" {
			s := segment{text: text}
			if fresh {
				s.paint = colored.warning
			}
			segments = append(segments, s)
		}
	}
	if m.isNew() {
		return segments
	}
	workers := tallySegment(m.workers, drawn)
	workers.right = true
	return append(segments,
		workers,
		segment{text: m.session.Model, rank: modelRank, right: true},
		m.context(drawn))
}

// idSegment is the session's ID, whole or not at all, as IDs made close together begin alike.
func (m *model) idSegment(drawn bool) segment {
	if !drawn {
		return segment{text: "session " + m.session.SessionID, rank: idRank}
	}
	return segment{text: idIcon + " " + m.session.SessionID, rank: idRank}
}

// tallySegment shows how many workers there are, with how many of them are active in brackets when any are, and nothing
// when there are none. The plain status names them instead of drawing their icon.
func tallySegment(c count, drawn bool) segment {
	if c.total == 0 {
		return segment{rank: workersRank}
	}
	number := fmt.Sprint(c.total)
	if c.active > 0 {
		number = fmt.Sprintf("%d (%d)", c.total, c.active)
	}
	if !drawn {
		return segment{text: "workers " + number, rank: workersRank}
	}
	return segment{text: workersIcon + " " + number, rank: workersRank}
}

// context is how much of the context window is left: amber below 30%, red below 10%. The plain status, for tests and
// transcripts, names it instead of drawing its icon.
func (m *model) context(drawn bool) segment {
	left := m.conv.ContextLeft()
	if !drawn {
		return segment{text: fmt.Sprintf("context %d%%", left), rank: contextRank, right: true}
	}
	s := segment{text: fmt.Sprintf("%s %d%%", battery(left), left), rank: contextRank, right: true}
	switch {
	case left < 10:
		s.paint = colored.failed
	case left < 30:
		s.paint = colored.warning
	}
	return s
}

// statusText is the bottom row as the plain view prints it. The status bar is the left group, a gap, then the right
// group.
func (m *model) statusText() string {
	if a := m.covering(); a.text != "" {
		return a.text
	}
	segments := m.segments(false, math.MaxInt)
	texts := make([]string, len(segments))
	for i, s := range segments {
		texts[i] = s.text
	}
	left, right := sides(segments, texts)
	switch {
	case len(left) == 0:
		return strings.Join(right, dotSep)
	case len(right) == 0:
		return strings.Join(left, dotSep)
	}
	return strings.Join([]string{strings.Join(left, dotSep), strings.Join(right, dotSep)}, strings.Repeat(" ", groupGap))
}

// sides splits the shown texts into the left and the right group, leaving out the empty ones.
func sides(segments []segment, shown []string) (left, right []string) {
	for i, text := range shown {
		switch {
		case text == "":
		case segments[i].right:
			right = append(right, text)
		default:
			left = append(left, text)
		}
	}
	return left, right
}

// statusLine is the bottom row as drawn, at most width wide. The status bar has the left group at its start and the
// right group at its end, at least groupGap blank columns apart. Segments are placed by rank. Those before the context
// gauge are cut or dropped where they don't fit; from the gauge on, the first rank that doesn't fit is dropped whole,
// with every rank after it.
func (m *model) statusLine(width int) string {
	line, _ := m.statusBar(width)
	return line
}

// overID is whether a place on the screen has the session's ID drawn on it.
func (m *model) overID(x, y int) bool {
	if y != m.height-1 {
		return false
	}
	_, id := m.statusBar(m.barWidth())
	return x >= barMargin && x < barMargin+id
}

// statusBar is statusLine with how many columns at its start are the session's ID and icon.
func (m *model) statusBar(width int) (line string, id int) {
	if a := m.covering(); a.text != "" {
		return ansi.Truncate(a.drawn, width, "…"), 0
	}
	segments := m.segments(true, width)
	shown := make([]string, len(segments))
	used := func() int {
		left, right := sides(segments, shown)
		n := ansi.StringWidth(strings.Join(left, dotSep)) + ansi.StringWidth(strings.Join(right, dotSep))
		if len(left) > 0 && len(right) > 0 {
			n += groupGap
		}
		return n
	}
	for rank := range contextRank {
		for i, s := range segments {
			if s.rank != rank {
				continue
			}
			shown[i] = s.text
			if over := used() - width; over > 0 {
				shown[i] = ""
				if room := ansi.StringWidth(s.text) - over; room >= minCut {
					shown[i] = ansi.Truncate(s.text, room, "…")
				}
			}
		}
	}
	for rank := contextRank; rank <= idRank; rank++ {
		before := slices.Clone(shown)
		for i, s := range segments {
			if s.rank == rank {
				shown[i] = s.text
			}
		}
		if used() > width {
			shown = before
			break
		}
	}
	for i, s := range segments {
		if s.rank == idRank {
			id = ansi.StringWidth(shown[i])
		}
	}
	// The bar's own text is grey, so it stays out of the way of the conversation; a segment with a paint keeps it.
	for i, text := range shown {
		switch {
		case text == "":
		case segments[i].paint != nil:
			shown[i] = segments[i].paint(text)
		default:
			shown[i] = colored.status(text)
		}
	}
	left, right := sides(segments, shown)
	separator := colored.status(dotSep)
	l, r := strings.Join(left, separator), strings.Join(right, separator)
	if r == "" {
		return ansi.Truncate(l, width, "…"), id
	}
	return l + strings.Repeat(" ", max(0, width-ansi.StringWidth(l)-ansi.StringWidth(r))) + r, id
}

func (m *model) alert() string {
	return m.alertText
}

// alertRows is the alert as drawn. Why the session wasn't created is read in full, as nothing works until it is put
// right, over at most a third of the window; any other alert is cut to one row.
func (m *model) alertRows() []string {
	switch {
	case m.alertText == "":
		return nil
	case !m.isNew() || m.width == 0:
		return []string{ansi.Truncate(m.alertText, m.width, "…")}
	}
	rows := strings.Split(ansi.Wrap(m.alertText, m.width, ""), "\n")
	if most := max(1, m.height/3); len(rows) > most {
		rows = rows[:most]
		rows[most-1] = ansi.Truncate(rows[most-1], max(0, m.width-1), "") + "…"
	}
	return rows
}
