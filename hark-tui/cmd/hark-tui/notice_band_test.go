package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/conversation"
)

const (
	sentAt  = "2026-12-22T14:05:00Z"
	stamped = "  12/22/2026 · 2:05 PM"
)

func finished(reason string, errors ...string) string {
	list, _ := json.Marshal(append([]string{}, errors...))
	return `{"type":"turn-ended.v1","reason":"` + reason + `","errors":` + string(list) + `}`
}

// fromSession is a message session abc wrote, and fromChild one hark sent as its notice.
func fromSession(position int64, id, text string) client.Event {
	data, _ := json.Marshal(map[string]string{"messageId": id, "from": "session:abc", "text": text})
	return client.Event{Event: api.Event{Position: position, Type: "message-received.v1", RecordedAt: sentAt, Data: jsontext.Value(data), Metadata: jsontext.Value(`{"client":"none"}`)}}
}

func fromChild(position int64, id, text string) client.Event {
	e := fromSession(position, id, text)
	e.Metadata = jsontext.Value(`{"client":"notify"}`)
	return e
}

// block is the rows between the edges of the first band of the content, without their fill.
func (m *model) block(t *testing.T) []string {
	t.Helper()
	top := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▅") })
	var rows []string
	for i := top + 1; top >= 0 && i < len(m.lines); i++ {
		if row := ansi.Strip(m.lines[i]); !strings.HasPrefix(row, "▀") {
			rows = append(rows, inside(row))
		} else {
			return rows
		}
	}
	t.Fatalf("no band:\n%s", strings.Join(m.lines, "\n"))
	return nil
}

// noticeRow is a one-row band of another session's at 80 columns, as block gives it, with the date then more.
func noticeRow(text, more string) string {
	return inside(oneRow(noticeIcon, text, strings.TrimSpace(stamped)+more, 80))
}

func copying(t *testing.T, width int) (*model, *[]string) {
	t.Helper()
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	return m, &copied
}

func TestANoticeIsABlockWithItsSentenceAndTheDate(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"completed":   {finished("completed"), []string{noticeRow("Subagent finished its turn", "")}},
		"interrupted": {finished("interrupted"), []string{noticeRow("Subagent's turn was interrupted", "")}},
		"failed":      {finished("error", "boom", "bang"), []string{"Subagent's turn failed", "", "boom; bang", noticeIcon + stamped}},
		"killed":      {`{"type":"session-killed.v1","by":"user"}`, []string{noticeRow("Subagent was killed by you", "")}},
		"archived":    {`{"type":"session-archived.v1","by":"user"}`, []string{noticeRow("Subagent was archived by you", "")}},
	} {
		m := testModel(t, &fakeAPI{})
		m.events(fromChild(1, "m1", c.text))
		if got := m.block(t); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestAFailedTurnsErrorIsCleanedCutToThreeRowsAndRed(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.events(fromChild(1, "m1", finished("error", "\x1b[31mfirst\x1b[0m\x07\nsecond\nthird\nfourth")))
	want := []string{"Subagent's turn failed", "", "first", "second", "third…", noticeIcon + stamped}
	if got := m.block(t); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	red := "38;2;252;117;101"
	if fgBefore(t, m.lines[3], "first") != red || fgBefore(t, m.lines[1], "Subagent") != purpleText || fgBefore(t, m.lines[6], noticeIcon) != purpleFoot {
		t.Errorf("the error doesn't stand out: %q", m.lines)
	}
}

func TestAQueuedNoticeSaysSoInItsFooterAndItsTextRowsStay(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var e events
	e.add("turn-started.v1", `{"messageIds":[]}`)
	m.events(e.list...)
	m.events(fromChild(2, "m1", finished("error", "boom")))
	queued := m.block(t)
	if want := []string{"Subagent's turn failed", "", "boom", noticeIcon + "  queued · 12/22/2026 · 2:05 PM"}; !slices.Equal(queued, want) {
		t.Errorf("queued: got %q, want %q", queued, want)
	}
	if strings.Contains(strings.Join(m.lines, "\n"), "(queued)") {
		t.Error("the text says it is queued")
	}
	e.position = 2
	e.list = nil
	e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`).add("turn-started.v1", `{"messageIds":["m1"]}`)
	m.events(e.list...)
	started := m.block(t)
	if got := started[len(started)-1]; got != noticeIcon+stamped || !slices.Equal(started[:len(started)-1], queued[:len(queued)-1]) {
		t.Errorf("once its turn started: got %q after %q", started, queued)
	}
}

func TestAReopenedSessionShowsTheOriginalDates(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	old := fromChild(1, "m1", finished("completed"))
	old.RecordedAt = "2025-03-04T09:07:00Z"
	m.events(old)
	if got := m.block(t); !strings.HasSuffix(got[0], "  03/04/2025 · 9:07 AM") {
		t.Errorf("got %q", got)
	}
}

func TestALongWrittenMessageFromAnotherSessionShowsInFull(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.events(fromSession(1, "m1", "one\ntwo\nthree\nfour\n\tfive\n\n"))
	want := []string{"Session abc", strings.Repeat("▄", 80), "one", "two", "three", "four", "    five", "", noticeIcon + stamped}
	if got := m.block(t); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTrailingWhiteSpaceInAWrittenMessageAddsNoRow(t *testing.T) {
	for _, end := range []string{"\n", "\r\n\r\n", "\n \n", "\n\t", strings.Repeat(" ", 100)} {
		m := testModel(t, &fakeAPI{})
		m.events(fromSession(1, "m1", "hi"+end))
		if got, want := m.block(t), []string{noticeRow("Session abc  hi", "")}; !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", end, got, want)
		}
	}
}

func TestACopyOfAWrittenMessageFromAnotherSessionHoldsOnlyItsText(t *testing.T) {
	const text = "one\ntwo\nthree\nfour\nfive"
	for _, width := range []int{14, 30, 80} {
		m, copied := copying(t, width)
		m.events(fromSession(1, "m1", text))
		dragCopy(t, m, 0, 0, width-1, m.ends[0]-1)
		if want := []string{text}; !slices.Equal(*copied, want) {
			t.Errorf("at %d, copied %q, want %q", width, *copied, want)
		}
	}
}

func TestAFailedTurnsErrorCanBeCopied(t *testing.T) {
	const sentence = "Subagent's turn failed"
	for name, c := range map[string]struct {
		error          string
		x0, y0, x1, y1 int
		want           string
	}{
		"short":                {"boom", 0, 0, 39, 5, sentence + "\nboom"},
		"the error alone":      {"boom", 0, 3, 39, 3, "boom"},
		"cut":                  {"first\nsecond\nthird\nfourth", 0, 0, 39, 7, sentence + "\nfirst\nsecond\nthird"},
		"from the second row":  {"first\nsecond\nthird\nfourth", 0, 4, 39, 5, "second\nthird"},
		"ending in the second": {"first\nsecond\nthird\nfourth", 0, 3, 3, 4, "first\nsec"},
		"the footer":           {"first\nsecond\nthird\nfourth", 0, 6, 39, 7, ""},
	} {
		m, copied := copying(t, 40)
		m.events(fromChild(1, "m1", finished("error", c.error)))
		dragCopy(t, m, c.x0, c.y0, c.x1, c.y1)
		if want := copies(c.want); !slices.Equal(*copied, want) {
			t.Errorf("%s: copied %q, want %q", name, *copied, want)
		}
	}
}

func TestATitleArrivingLateRedrawsTheBlock(t *testing.T) {
	m, copied := copying(t, 30)
	m.events(fromChild(1, "m1", finished("error", "boom")))
	m.Update(titleMsg{"abc", "a title long enough to wrap the sentence"})
	want := []string{`Subagent "a title long`, "enough to wrap the sentence\"", "turn failed", "", "boom", noticeIcon + stamped}
	if got := m.block(t); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	dragCopy(t, m, 0, 0, 29, m.ends[0]-1)
	if len(*copied) != 1 || !strings.HasSuffix((*copied)[0], "turn failed\nboom") {
		t.Errorf("copied %q", *copied)
	}
}

func TestAWrittenMessageFromAnotherSessionKeepsItsThumbnailsAboveTheFooter(t *testing.T) {
	it := &conversation.Item{Kind: conversation.UserMessage, From: "session:abc", Text: "look", Images: []api.ReceivedImage{{Number: 1}}}
	text := colored.render(it, 40)
	rows := strings.Split(ansi.Strip(text), "\n")
	row, boxes, ok := colored.thumbsAt(it, text, 40)
	if !ok || len(boxes) != 1 || boxes[0].Min.X != bandEdge || row != 3+titleRows || len(rows) != row+thumbRows+bandFoot+1 {
		t.Errorf("thumbnails at %d, %v (%v) of %q", row, boxes, ok, rows)
	}
}

func TestANarrowWindowDrawsOtherSessionsBlocksWithoutOverflowing(t *testing.T) {
	at := time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)
	var items []*conversation.Item
	for _, text := range []string{"one two three four five six seven", finished("completed"), costing(finished("completed"), `79279`, `{"in":7797,"out":1633}`), finished("error", "a long error that wraps and wraps and wraps and wraps")} {
		for _, queued := range []bool{false, true} {
			items = append(items, &conversation.Item{Kind: conversation.UserMessage, From: "session:abc", Client: noticeClient, Text: text, At: at, Queued: queued})
		}
	}
	for width := range 41 {
		m, _ := copying(t, width)
		m.events(fromChild(1, "m1", finished("error", "boom")), fromSession(2, "m2", "hello there"))
		m.View()
		if width > 0 {
			dragCopy(t, m, 0, 0, width-1, 29)
		}
		for _, it := range items {
			for _, row := range strings.Split(ansi.Strip(inUTC().draw(it, width, nil, "a title")), "\n") {
				if ansi.StringWidth(row) != max(width, 3) {
					t.Errorf("at %d, a row is %d wide: %q", width, ansi.StringWidth(row), row)
				}
			}
		}
	}
}

func TestOtherSessionsBlocksAreReadableAndNotFilledLikeYours(t *testing.T) {
	other, queued := defaultTheme.other, defaultTheme.otherQueued
	for name, c := range map[string]struct {
		fg, bg color.Color
		least  float64
	}{
		"text":        {other.text, other.fill, 4.5},
		"error":       {other.problem, other.fill, 4.5},
		"footer":      {other.icon, other.fill, 3},
		"queued text": {queued.text, queued.fill, 3},
	} {
		if got := contrast(c.fg, c.bg); got < c.least {
			t.Errorf("%s: contrast %.2f, want at least %v", name, got, c.least)
		}
	}
	for _, mine := range []bandLook{defaultTheme.you, defaultTheme.youQueued, defaultTheme.unsent} {
		if other.fill == mine.fill || queued.fill == mine.fill {
			t.Errorf("a fill is one of yours: %v", mine.fill)
		}
	}
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(a, b color.Color) float64 {
	luminance := func(c color.Color) float64 {
		r, g, bl, _ := c.RGBA()
		linear := func(v uint32) float64 {
			f := float64(v) / 0xffff
			if f <= 0.04045 {
				return f / 12.92
			}
			return math.Pow((f+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(bl)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// costing adds what the turn took to a turn-end notice.
func costing(notice, duration, tokens string) string {
	return strings.TrimSuffix(notice, "}") + `,"durationMs":` + duration + `,"tokens":` + tokens + `}`
}

func TestATurnEndNoticesFooterShowsWhatTheTurnTook(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"both":             {costing(finished("completed"), `79279`, `{"in":7797,"out":1633}`), " · 1m19s · ↑ 7.8k ↓ 1.6k"},
		"no tokens":        {costing(finished("interrupted"), `380`, `"none"`), " · 380ms"},
		"no duration":      {costing(finished("error", "boom"), `"none"`, `{"in":512,"out":3}`), " · ↑ 512 ↓ 3"},
		"nothing reported": {costing(finished("completed"), `"none"`, `"none"`), ""},
		"half the tokens":  {costing(finished("completed"), `5000`, `{"in":512}`), " · 5s"},
		"a shape not seen": {costing(finished("completed"), `{}`, `[1]`), ""},
		"the old shape":    {finished("completed"), ""},
	} {
		m := testModel(t, &fakeAPI{})
		m.events(fromChild(1, "m1", c.text))
		got := m.block(t)
		if !strings.HasSuffix(got[len(got)-1], stamped+c.want) {
			t.Errorf("%s: got %q, want the date then %q", name, got, c.want)
		}
	}
}

func TestAQueuedNoticesFooterSaysQueuedFirst(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var e events
	m.events(e.add("turn-started.v1", `{"messageIds":[]}`).list...)
	m.events(fromChild(2, "m1", costing(finished("completed"), `79279`, `{"in":7797,"out":1633}`)))
	got := m.block(t)
	if want := "  queued · 12/22/2026 · 2:05 PM · 1m19s · ↑ 7.8k ↓ 1.6k"; !strings.HasSuffix(got[len(got)-1], want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestANoticeWithAFieldThisDoesntKnowIsStillANotice(t *testing.T) {
	for text, want := range map[string]string{
		`{"type":"turn-ended.v1","reason":"completed","errors":[],"new":{"a":1}}`: "Subagent finished its turn",
		`{"type":"session-killed.v1","by":"user","new":1}`:                        "Subagent was killed by you",
	} {
		m := testModel(t, &fakeAPI{})
		m.events(fromChild(1, "m1", text))
		if got := m.block(t); got[0] != noticeRow(want, "") {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
	}
}

func TestEachNoticeKeepsItsOwnNumbers(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.events(fromChild(1, "m1", costing(finished("completed"), `1000`, `{"in":10,"out":1}`)),
		fromChild(2, "m2", costing(finished("completed"), `2000`, `{"in":20,"out":2}`)))
	view := ansi.Strip(strings.Join(m.lines, "\n"))
	first, second := strings.Index(view, "· 1s · ↑ 10 ↓ 1"), strings.Index(view, "· 2s · ↑ 20 ↓ 2")
	if first < 0 || second < first {
		t.Errorf("each notice should show its own numbers:\n%s", view)
	}
}
