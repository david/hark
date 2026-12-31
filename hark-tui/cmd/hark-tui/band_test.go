package main

import (
	"encoding/json/jsontext"
	"errors"
	"image/color"
	"regexp"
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

var callCosts = regexp.MustCompile(` {2,}(\d\S*( · +[~<]\S+)?|[~<]\S+)$`)

var callSpinner = regexp.MustCompile(` {2,}([` + strings.Join(workingFrames, "") + `])$`)

// flat turns the stripped view back into the layout older tests spell: the band blocks become lines such as "you:
// text", the edge rows, the empty row, the footer and the columns around the text go, and an icon with its two spaces becomes the old one-cell
// mark and one space. A one-row band loses its icon and stamp. Each call of a band becomes a line
// such as " ≡ Count", without its time and tokens. Tests of the icons and the columns themselves look at the real rows.
func flat(view string) string {
	marks := strings.NewReplacer(runningGlyph, "⠋", workingFrames[0], "⠋", foldedGlyph, "≡", contextGlyph, "↻", doneGlyph, "·", stoppedGlyph, "·", failedGlyph, "✗")
	var out, band []string
	inBand := false
	for _, row := range strings.Split(view, "\n") {
		switch {
		case strings.HasPrefix(row, "▅"):
			inBand, band = true, nil
		case strings.HasPrefix(row, "▀"):
			if inBand && len(band) > 0 && strings.HasPrefix(band[0], foldedGlyph+"  ") {
				for _, row := range band {
					out = append(out, " "+strings.Replace(marks.Replace(callSpinner.ReplaceAllString(callCosts.ReplaceAllString(row, ""), " $1")), "  ", " ", 1))
				}
				inBand = false
				continue
			}
			if inBand && len(band) == 1 {
				out = append(out, "you: "+rowText(band[0]))
			}
			if inBand && len(band) > bandFoot {
				band[0] = "you: " + band[0]
				out = append(out, band[:len(band)-bandFoot]...)
			}
			inBand = false
		// What parts an open run's line from its calls.
		case inBand && strings.HasPrefix(row, "▄") && strings.HasPrefix(band[0], foldedGlyph):
		case inBand:
			band = append(band, inside(row))
		case !inBand && strings.HasPrefix(row, " ") && !strings.HasPrefix(row, "  ") && strings.Contains(row, "  ") && (marks.Replace(row) != row || strings.HasPrefix(row, " ·  ")):
			out = append(out, strings.Replace(marks.Replace(row), "  ", " ", 1))
		case !inBand && strings.HasPrefix(row, "    "):
			out = append(out, row[1:])
		default:
			out = append(out, row)
		}
	}
	return strings.Join(out, "\n")
}

// inside is a band's row without its fill.
func inside(row string) string {
	return strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(row, "█"), "█"), " ")
}

var rowStamp = regexp.MustCompile(` {2,}(queued( · .*)?|\d\d/\d\d/\d{4} · .*)$`)

// rowText is the text of a one-row band's row, given without its fill.
func rowText(row string) string {
	return rowStamp.ReplaceAllString(ansi.TruncateLeft(row, gutter-bandEdge, ""), "")
}

// oneRow is a one-row band's row.
func oneRow(icon, text, details string, width int) string {
	return "█" + icon + "  " + text + strings.Repeat(" ", width-5-ansi.StringWidth(text+details)) + details + "█"
}

// inUTC draws times in UTC, so a test doesn't depend on the machine's time zone.
func inUTC() styles {
	s := colored
	s.clock.zone = time.UTC
	return s
}

func bandRows(it *conversation.Item, width int) []string {
	return strings.Split(ansi.Strip(colored.render(it, width)), "\n")
}

func TestTheIconIsOneColumnWide(t *testing.T) {
	if w := ansi.StringWidth(bandIcon); w != 1 {
		t.Fatalf("the icon is %d columns wide", w)
	}
}

func TestAUserMessageIsAFullWidthBand(t *testing.T) {
	rows := bandRows(mine("hello\nyou"), 20)
	want := []string{strings.Repeat("▅", 20), "█hello" + strings.Repeat(" ", 13) + "█", "█you" + strings.Repeat(" ", 15) + "█", "█" + strings.Repeat(" ", 18) + "█", "█" + bandIcon + strings.Repeat(" ", 17) + "█", strings.Repeat("▀", 20)}
	if !slices.Equal(rows, want) {
		t.Errorf("got %q, want %q", rows, want)
	}
}

func TestAWrappedBandKeepsEveryLineInsideAndInTheSecondColumn(t *testing.T) {
	text := "one two three four five six seven eight nine ten"
	for _, width := range []int{12, 20, 33} {
		rows := bandRows(&conversation.Item{Kind: conversation.UserMessage, From: "user", Text: text}, width)
		if len(rows) < 6 {
			t.Fatalf("at %d, it didn't wrap: %q", width, rows)
		}
		for i, row := range rows {
			if ansi.StringWidth(row) != width {
				t.Errorf("at %d, row %d is %d wide: %q", width, i, ansi.StringWidth(row), row)
			}
		}
		for _, row := range rows[1 : len(rows)-3] {
			if !strings.HasPrefix(row, "█") || strings.HasPrefix(row, "█ ") {
				t.Errorf("at %d, a text row doesn't start in the second column: %q", width, row)
			}
		}
	}
}

// Another session's block: its purple fill, which the edges draw as a foreground, and its light text and footer.
const (
	purpleFill, purpleEdge = "48;2;67;48;63", "38;2;67;48;63"
	purpleText, purpleFoot = "38;2;213;196;161", "38;2;176;138;155"
)

func TestAMessageFromAnotherSessionIsAPurpleBandWithLightText(t *testing.T) {
	other := &conversation.Item{Kind: conversation.UserMessage, From: "session:abc", Text: "hi"}
	raw := colored.render(other, 30)
	want := []string{strings.Repeat("▅", 30), oneRow(noticeIcon, "Session abc  hi", "", 30), strings.Repeat("▀", 30)}
	if rows := strings.Split(ansi.Strip(raw), "\n"); !slices.Equal(rows, want) {
		t.Errorf("got %q, want %q", rows, want)
	}
	rows := strings.Split(raw, "\n")
	checkBlockColours(t, "purple", rows, 30, len("Session abc"), defaultTheme.other)
	if !strings.Contains(rows[0], purpleEdge) || !strings.Contains(rows[2], purpleEdge) || !strings.Contains(rows[1], purpleFill) {
		t.Errorf("the block isn't purple: %q", raw)
	}
	if fgBefore(t, rows[1], "Session") != purpleText || fgBefore(t, rows[1], noticeIcon) != purpleFoot {
		t.Errorf("the text or the icon has another colour: %q", raw)
	}
	other.Queued = true
	queued := colored.render(other, 30)
	stripped, drawn := strings.Split(ansi.Strip(queued), "\n"), strings.Split(queued, "\n")
	if stripped[1] != oneRow(noticeIcon, "Session abc  hi", "queued", 30) {
		t.Errorf("a queued one doesn't say so: %q", stripped)
	}
	if !strings.Contains(queued, "48;2;52;42;50") || fgBefore(t, drawn[1], "Session") != "38;2;168;153;132" || fgBefore(t, drawn[1], noticeIcon) != "38;2;125;97;112" {
		t.Errorf("a queued one isn't dimmer: %q", queued)
	}
}

func TestAQueuedBandIsDimmerAndSaysSo(t *testing.T) {
	sent := &conversation.Item{Kind: conversation.UserMessage, From: "user", Text: "hi"}
	queued := &conversation.Item{Kind: conversation.UserMessage, From: "user", Text: "hi", Queued: true}
	queued.At = time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)
	rows := strings.Split(ansi.Strip(inUTC().render(queued, 40)), "\n")
	if rows[1] != "█"+bandIcon+"  hi    queued · 12/22/2026 · 2:05 PM█" {
		t.Errorf("got %q", rows)
	}
	queued.At = time.Time{}
	if got, want := strings.Split(ansi.Strip(inUTC().render(queued, 40)), "\n")[1], "█"+bandIcon+"  hi"+strings.Repeat(" ", 27)+"queued█"; got != want {
		t.Errorf("without a time: got %q, want %q", got, want)
	}
	if a, b := colored.render(sent, 30), colored.render(queued, 30); strings.SplitN(a, "\n", 2)[0] == strings.SplitN(b, "\n", 2)[0] {
		t.Error("a queued band's colour is the same as a sent one's")
	}
}

func TestACopyOfAMessageHoldsOnlyItsText(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: 26, Height: 14})
	e := received(1, "m1", "alpha beta gamma delta epsilon")
	e.RecordedAt = "2026-12-22T14:05:00Z"
	m.events(e)
	if !strings.Contains(ansi.Strip(m.lines[4]), bandIcon+"  12/22/2026 · 2:05 PM") {
		t.Fatalf("set up: no footer: %q", ansi.Strip(m.lines[4]))
	}
	dragCopy(t, m, 0, 0, 25, 5)
	if want := []string{"alpha beta gamma delta epsilon"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func TestAResizeRedrawsTheBandToTheNewWidth(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 14})
	m.events(received(1, "m1", "hello"))
	for _, width := range []int{30, 50, 20} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 14})
		if got := ansi.StringWidth(m.lines[0]); got != width || !strings.HasPrefix(ansi.Strip(m.lines[0]), "▅") {
			t.Errorf("at %d, the top edge is %d wide: %q", width, got, ansi.Strip(m.lines[0]))
		}
	}
}

func TestACopyOfAnotherSessionsMessageLeavesOutTheSenderName(t *testing.T) {
	const id = "00000000-0000-7000-8000-000000000001"
	for _, title := range []string{
		"", "Move to new repo", "Café menu", "Don’t retry", "移動する", "Plan — part 2", "Ship 🚀 it", "No\u00a0break",
		strings.Repeat("a long title ", 15), strings.Repeat("移動\u3000する", 25),
	} {
		sender := "Session " + id
		if title != "" {
			sender = `Session "` + title + `"`
		}
		for _, width := range []int{30, 45, 60, 80, 100, 200} {
			m := testModel(t, &fakeAPI{titles: map[string]string{id: title}})
			var copied []string
			m.copier = func(text string) error {
				copied = append(copied, text)
				return nil
			}
			m.Update(tea.WindowSizeMsg{Width: width, Height: 60})
			m.events(client.Event{Event: api.Event{Position: 1, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"m1","from":"session:` + id + `","text":"hello"}`)}})
			m.Update(m.lookUp(id)())
			first := inside(ansi.Strip(m.lines[1]))
			want := strings.TrimRight(ansi.Truncate(sender, width-2*bandEdge, "…"), " ")
			if m.ends[0] == oneRowBand {
				want = noticeIcon + "  " + sender + "  hello"
				first = first[:min(len(first), len(want))]
			}
			if first != want {
				t.Fatalf("at %d titled %q, the band's sender shows as %q, want %q", width, title, first, want)
			}
			dragCopy(t, m, 0, 0, width-1, m.ends[0]-1)
			if want := []string{"hello"}; !slices.Equal(copied, want) {
				t.Errorf("at %d titled %q, copied %q, want %q", width, title, copied, want)
			}
		}
	}
}

func TestBandTextNeverTouchesTheRightEdge(t *testing.T) {
	text := strings.Repeat("wordy ", 30) + strings.Repeat("x", 80)
	for _, width := range []int{10, 24, 40, 60} {
		rows := bandRows(&conversation.Item{Kind: conversation.UserMessage, From: "user", Text: text}, width)
		for _, row := range rows[1 : len(rows)-1] {
			if !strings.HasSuffix(row, "█") || ansi.StringWidth(row) != width {
				t.Errorf("at %d, a text row doesn't end with █ at the edge: %q", width, row)
			}
		}
		if rows[0] != strings.Repeat("▅", width) || rows[len(rows)-1] != strings.Repeat("▀", width) {
			t.Errorf("at %d, an edge row isn't full width", width)
		}
	}
}

func notified(text string) *conversation.Item {
	return &conversation.Item{Kind: conversation.UserMessage, From: "session:abc", Client: noticeClient, Text: text}
}

func TestANoticeFromAChildShowsAsAnEnglishSentenceWithoutTheSender(t *testing.T) {
	for text, want := range map[string]string{
		`{"type":"turn-ended.v1","reason":"completed","errors":[]}`:          "Subagent finished its turn",
		`{"type":"turn-ended.v1","reason":"interrupted","errors":[]}`:        "Subagent's turn was interrupted",
		`{"type":"turn-ended.v1","reason":"error","errors":["boom","bang"]}`: "Subagent's turn failed: boom; bang",
		`{"type":"turn-ended.v1","reason":"error","errors":[]}`:              "Subagent's turn failed",
		`{"type":"session-killed.v1","by":"user"}`:                           "Subagent was killed by you",
		`{"type":"session-archived.v1","by":"session:xyz"}`:                  "Subagent was archived by session xyz",
	} {
		sentence, why, failed := strings.Cut(want, ": ")
		rows := bandRows(notified(text), 70)
		expect := []string{noticeIcon + "  " + sentence}
		if failed {
			expect = []string{sentence, "", why, noticeIcon}
		}
		var got []string
		for _, row := range rows[1 : len(rows)-1] {
			got = append(got, inside(row))
		}
		if !slices.Equal(got, expect) {
			t.Errorf("%s: got %q, want %q", text, got, expect)
		}
		if got := plain.render(notified(text), 0); got != want {
			t.Errorf("%s: plain got %q", text, got)
		}
	}
}

func TestOtherTextFromAChildIsNotANotice(t *testing.T) {
	for _, text := range []string{
		"all done", `{"type":"other.v1"}`, `{"type":"turn-ended.v1","reason":"completed"}`, `{"type":"turn-ended.v1","reason":"weird","errors":[]}`,
		`{"type":"turn-ended.v1","reason":5,"errors":[]}`, `{"type":"session-killed.v1"}`, `[1]`, ``, `{"type":"turn-ended.v1","reason":"completed","errors":[]} and more`,
	} {
		rows := bandRows(notified(text), 120)
		if !strings.Contains(rows[1], "Session abc  ") {
			t.Errorf("%q: got %q, want an ordinary message from the session", text, rows[1])
		}
	}
	for _, label := range []string{"", "none", "hark-tui"} {
		written := notified(`{"type":"turn-ended.v1","reason":"completed","errors":[]}`)
		written.Client = label
		if rows := bandRows(written, 120); !strings.Contains(rows[1], `Session abc  {"type"`) {
			t.Errorf("labelled %q: got %q, want it as written", label, rows[1])
		}
	}
	user := &conversation.Item{Kind: conversation.UserMessage, From: "user", Client: noticeClient, Text: `{"type":"turn-ended.v1","reason":"completed","errors":[]}`}
	if rows := bandRows(user, 100); !strings.Contains(rows[1], `"type"`) {
		t.Errorf("your own message was taken for a notice: %q", rows[1])
	}
}

func TestACopyOfANoticeHoldsTheSentence(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 14})
	m.events(client.Event{Event: api.Event{Position: 1, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"m1","from":"session:abc","text":"{\"type\":\"turn-ended.v1\",\"reason\":\"completed\",\"errors\":[]}"}`), Metadata: jsontext.Value(`{"client":"notify"}`)}})
	dragCopy(t, m, 0, 0, 59, m.ends[0]-1)
	if want := []string{"Subagent finished its turn"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func mine(text string) *conversation.Item {
	return &conversation.Item{Kind: conversation.UserMessage, From: "user", Text: text}
}

func TestTheIconIsFollowedByASpaceNotABlock(t *testing.T) {
	it := mine("hello\nyou")
	it.At = time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)
	rows := strings.Split(inUTC().render(it, 30), "\n")
	footer := rows[len(rows)-2]
	if !strings.HasPrefix(ansi.Strip(footer), "█"+bandIcon+"  12/22/2026 · 2:05 PM") {
		t.Fatalf("got %q", ansi.Strip(footer))
	}
	if !strings.Contains(footer, bandIcon+"  12/22/2026") {
		t.Errorf("the icon and the spaces aren't drawn together: %q", footer)
	}
	for _, row := range rows[:len(rows)-2] {
		if strings.Contains(row, bandIcon) {
			t.Errorf("the icon is outside the footer: %q", ansi.Strip(row))
		}
	}
	notice := bandRows(notified(`{"type":"turn-ended.v1","reason":"completed","errors":[]}`), 30)
	if !strings.HasPrefix(notice[1], "█Subagent") || !strings.HasPrefix(notice[3], "█"+noticeIcon+"  ") {
		t.Errorf("the notice icon isn't in the footer, two spaces after it: %q", notice)
	}
}

func TestYourMessageShowsInFullAboveAnEmptyRowAndTheFooter(t *testing.T) {
	edge := func(r string) string { return strings.Repeat(r, 30) }
	row := func(text string) string { return "█" + text + strings.Repeat(" ", 28-ansi.StringWidth(text)) + "█" }
	want := []string{edge("▅"), row("one"), row("two"), row("three"), row("four"), row("five"), row(""), row(bandIcon + "  12/22/2026 · 2:05 PM"), edge("▀")}
	it := mine("one\ntwo\nthree\nfour\nfive")
	it.At = time.Date(2026, 12, 22, 14, 5, 59, 0, time.UTC)
	if got := strings.Split(ansi.Strip(inUTC().render(it, 30)), "\n"); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	long := "one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen"
	rows := bandRows(mine(long), 30)
	if len(rows) != 8 || strings.Contains(strings.Join(rows, ""), "…") {
		t.Errorf("a wrapped one was cut: %q", rows)
	}
	q := mine("a\nb\nc\nd")
	q.Queued = true
	if got := bandRows(q, 30); len(got) != 8 || inside(got[4]) != "d" {
		t.Errorf("a queued one was cut: %q", got)
	}
	full := &conversation.Item{Kind: conversation.UserMessage, From: "session:abc", Text: long}
	if got := bandRows(full, 30); len(got) < 4 || strings.Contains(strings.Join(got, ""), "…") {
		t.Errorf("another session's message was cut: %q", got)
	}
}

func TestTextWrapsOneColumnBeforeTheRightEdge(t *testing.T) {
	rows := bandRows(mine(strings.Repeat("x", 25)), 12)
	for _, row := range rows[1:3] {
		if row != "█xxxxxxxxxx█" {
			t.Errorf("got %q", rows)
		}
	}
}

func TestANarrowWindowCutsTheFooterAndNothingOverflows(t *testing.T) {
	it := mine("one two three four five six seven eight nine ten")
	it.At = time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)
	for width := range 30 {
		rows := strings.Split(ansi.Strip(inUTC().render(it, width)), "\n")
		for _, row := range rows {
			if ansi.StringWidth(row) != max(width, 3) {
				t.Errorf("at %d, a row is %d wide: %q", width, ansi.StringWidth(row), row)
			}
		}
		if width >= 8 && width < 25 && !strings.HasSuffix(rows[len(rows)-2], "…█") {
			t.Errorf("at %d, the footer isn't cut: %q", width, rows[len(rows)-2])
		}
		if width >= 25 && !strings.Contains(rows[len(rows)-2], "2:05 PM") {
			t.Errorf("at %d, the footer is cut: %q", width, rows[len(rows)-2])
		}
	}
}

func TestOnlyAMessageTheServerHasShowsItsTime(t *testing.T) {
	at := func(it *conversation.Item) *conversation.Item {
		it.At = time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)
		return it
	}
	footer := func(drawn string) string {
		rows := strings.Split(ansi.Strip(drawn), "\n")
		return inside(rows[len(rows)-2])
	}
	queued := at(mine("hi\nyou"))
	queued.Queued = true
	for name, c := range map[string]struct{ got, want string }{
		"queued":   {footer(inUTC().render(queued, 40)), bandIcon + "  queued · 12/22/2026 · 2:05 PM"},
		"sending":  {footer(pendingLine(inUTC(), &pendingSend{text: "hi\nyou"}, false, 40)), workingFrames[0]},
		"not sent": {footer(pendingLine(inUTC(), &pendingSend{text: "hi", err: errors.New("boom")}, false, 40)), bandIcon + "  not sent"},
	} {
		if c.got != c.want {
			t.Errorf("%s: the footer is %q, want %q", name, c.got, c.want)
		}
	}
}

func TestAQueuedMessageKeepsItsTextRowsWhenItsTurnStarts(t *testing.T) {
	const text = "one\ntwo\nthree\nfour"
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 30})
	var e events
	e.add("turn-started.v1", `{"messageIds":[]}`).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"one\ntwo\nthree\nfour"}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[]}`).
		add("turn-started.v1", `{"messageIds":["m1"]}`)
	e.list[1].RecordedAt = "2026-12-22T14:05:00Z"
	band := func() []string {
		for i, line := range m.lines {
			if strings.HasPrefix(ansi.Strip(line), "▅") {
				return strings.Split(ansi.Strip(strings.Join(m.lines[i:i+8], "\n")), "\n")
			}
		}
		t.Fatal("no band")
		return nil
	}
	m.events(e.list[:2]...)
	queued := band()
	if got, want := inside(queued[6]), bandIcon+"  queued · 12/22/2026 · 2:05 PM"; got != want || inside(queued[4]) != "four" {
		t.Errorf("queued: got %q, want %q below the text", queued, want)
	}
	top := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▅") })
	dragCopy(t, m, 0, top, 39, top+7)
	if want := []string{"one\ntwo\nthree\nfour"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
	m.events(e.list[2:]...)
	started := band()
	if got, want := inside(started[6]), bandIcon+"  12/22/2026 · 2:05 PM"; got != want || !slices.Equal(started[:6], queued[:6]) {
		t.Errorf("once its turn started: got %q, want the rows of %q and the footer %q", started, queued, want)
	}
}

func TestACopyOfAQueuedMessageHoldsOnlyItsText(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	var e events
	e.add("turn-started.v1", `{"messageIds":[]}`).add("message-received.v1", `{"messageId":"m1","from":"user","text":"short one"}`)
	m.events(e.list...)
	top := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▅") })
	dragCopy(t, m, 0, top, 79, top+2)
	if want := []string{"short one"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func TestACopyOfAWrappedMessageHoldsWhatItShows(t *testing.T) {
	const text = "one two three four five six seven eight nine ten eleven twelve thirteen fourteen\nfifteen sixteen"
	shown, _, _ := strings.Cut(text, "\n")
	all := func(from string) string { return shown[strings.Index(shown, from):] }
	for name, c := range map[string]struct {
		x0, y0, x1, y1 int
		want           string
	}{
		"the whole band":            {0, 0, 29, 7, text},
		"from the first row":        {9, 1, 29, 3, all("three")},
		"from the first row, below": {9, 1, 5, 6, text[strings.Index(text, "three"):]},
		"from the second row":       {7, 2, 29, 3, all("eight")},
		"from the third row":        {8, 3, 29, 3, all("thirteen")},
		"the first row only":        {1, 1, 7, 1, "one two"},
		"to the third row":          {1, 1, 29, 3, shown},
		"ending inside row two":     {1, 1, 5, 2, "one two three four five six seven"},
		"ending inside row three":   {1, 1, 6, 3, text[:strings.Index(text, " thirteen")]},
	} {
		m := testModel(t, &fakeAPI{})
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
		m.events(client.Event{Event: api.Event{Position: 1, Type: "message-received.v1", RecordedAt: "2026-12-22T14:05:00Z", Data: jsontext.Value(`{"messageId":"m1","from":"user","text":"` + strings.ReplaceAll(text, "\n", `\n`) + `"}`)}})
		dragCopy(t, m, c.x0, c.y0, c.x1, c.y1)
		if len(copied) != 1 || strings.TrimRight(copied[0], "\n") != c.want {
			t.Errorf("%s: copied %q, want %q", name, copied, c.want)
		}
	}
}

func TestEveryEntryKeepsItsIconInColumnTwoAndItsTextInColumnFive(t *testing.T) {
	call := func(done bool) *conversation.Item {
		return &conversation.Item{Kind: conversation.BashCall, Description: "Do it", Done: done}
	}
	for name, c := range map[string]struct {
		it    *conversation.Item
		glyph string
		text  string
	}{
		"running call":     {call(false), foldedGlyph, "Do it"},
		"ended call":       {call(true), foldedGlyph, "Do it"},
		"folded":           {&conversation.Item{Kind: conversation.BashCall, Folded: 3}, foldedGlyph, "Ran 3 commands"},
		"completed":        {&conversation.Item{Kind: conversation.TurnEnd, Reason: "completed"}, doneGlyph, "completed"},
		"turn interrupted": {&conversation.Item{Kind: conversation.TurnEnd, Reason: "interrupted", By: "user"}, stoppedGlyph, "interrupted by you"},
		"turn failed":      {&conversation.Item{Kind: conversation.TurnEnd, Reason: "error", Errors: []string{"boom"}}, failedGlyph, "failed"},
		"notice":           {&conversation.Item{Kind: conversation.Notice, Text: "session killed by user"}, "·", "session killed"},
		"context changed":  {&conversation.Item{Kind: conversation.ContextChanged, Text: "skill commit changed"}, contextGlyph, "skill commit changed"},
	} {
		first := strings.TrimPrefix(ansi.Strip(colored.render(c.it, 40)), strings.Repeat("▅", 40)+"\n")
		first = strings.Replace(strings.Split(first, "\n")[0], "█", " ", 1)
		if got := ansi.Cut(first, 0, gutter); got != " "+c.glyph+"  " || !strings.HasPrefix(ansi.Cut(first, gutter, 40), c.text) {
			t.Errorf("%s: got %q", name, first)
		}
	}
}

func TestACopyOfYourMessageKeepsItsIndents(t *testing.T) {
	const shown = "all:\n    go build ./...\n    go test ./...\n    go vet ./..."
	for name, c := range map[string]struct {
		x0, y0, x1, y1 int
		want           string
	}{
		"the whole band":             {0, 0, 39, 6, shown},
		"from an indented row":       {5, 2, 39, 4, shown[strings.Index(shown, "go build"):]},
		"ending inside an indented":  {1, 1, 6, 3, "all:\n    go build ./...\n    go"},
		"from the third into its go": {5, 3, 6, 3, "go"},
	} {
		m := testModel(t, &fakeAPI{})
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
		m.events(client.Event{Event: api.Event{Position: 1, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"m1","from":"user","text":"all:\n\tgo build ./...\n\tgo test ./...\n\tgo vet ./..."}`)}})
		dragCopy(t, m, c.x0, c.y0, c.x1, c.y1)
		if want := []string{c.want}; !slices.Equal(copied, want) {
			t.Errorf("%s: copied %q, want %q", name, copied, want)
		}
	}
}

func TestATurnFailedHeaderWrapsUnderItsText(t *testing.T) {
	it := &conversation.Item{Kind: conversation.TurnEnd, Reason: "error", Errors: []string{"boom"}, Metrics: conversation.Metrics{Elapsed: 3 * time.Second}}
	rows := strings.Split(ansi.Strip(colored.render(it, 12)), "\n")
	want := []string{" " + failedGlyph + "  3s ·", "    failed", "    boom"}
	if !slices.Equal(rows, want) {
		t.Errorf("got %q, want %q", rows, want)
	}
}

var sgrFg = regexp.MustCompile(`38;2;\d+;\d+;\d+`)

// The foreground the text after the first marker is drawn in: the last sequence before it that sets one.
func fgBefore(t *testing.T, row, marker string) string {
	t.Helper()
	i := strings.Index(row, marker)
	if i < 0 {
		t.Fatalf("no %q in %q", marker, row)
	}
	var fg string
	for _, seq := range regexp.MustCompile(`\x1b\[[0-9;]*m`).FindAllString(row[:i], -1) {
		if m := sgrFg.FindString(seq); m != "" {
			fg = m
		}
	}
	return fg
}

func TestYourBandsDrawTheirTextAndIconInTheColourTheInputTextIsTypedIn(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 12})
	for _, r := range "abc" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	rows := strings.Split(m.View().Content, "\n")
	typed := fgBefore(t, rows[len(rows)-3], "abc")
	if typed != codes(look{fg: defaultTheme.box.text}) {
		t.Fatalf("the typed text renders as %q", typed)
	}
	band := strings.Split(colored.render(mine("hello"), 30), "\n")[1]
	if got := fgBefore(t, band, "hello"); got != typed {
		t.Errorf("the band's text is %q, the input's %q", got, typed)
	}
	footer := strings.Split(colored.render(mine("hello"), 30), "\n")[1]
	sentIcon := fgBefore(t, footer, bandIcon)
	if want := codes(look{fg: defaultTheme.you.icon}); sentIcon != want {
		t.Errorf("the band's icon is %q, want the dimmer %q", sentIcon, want)
	}
	q := mine("hello")
	q.Queued = true
	queued := strings.Split(colored.render(q, 30), "\n")
	text, icon := fgBefore(t, queued[1], "hello"), fgBefore(t, queued[1], bandIcon)
	c := defaultTheme.youQueued
	if wantText, wantIcon := codes(look{fg: c.text}), codes(look{fg: c.icon}); text == typed || text != wantText || icon != wantIcon {
		t.Errorf("a queued band's text is %q and icon %q, want %q and %q", text, icon, wantText, wantIcon)
	}
}

func TestYourBandsShareTheInputBoxsColoursAndQueuedOnesDoNot(t *testing.T) {
	text := codes(look{fg: defaultTheme.box.text})
	if sent := colored.render(mine("hello"), 30); !strings.Contains(sent, boxFill) || !strings.Contains(sent, text) {
		t.Errorf("a sent band isn't in the box's colours: %q", sent)
	}
	q := mine("hello")
	q.Queued = true
	queued := colored.render(q, 30)
	if strings.Contains(queued, boxFill) || !strings.Contains(queued, codes(look{bg: defaultTheme.youQueued.fill})) || strings.Contains(queued, text) {
		t.Errorf("a queued band isn't in colours of its own: %q", queued)
	}
	if defaultTheme.box.fill != defaultTheme.you.fill || defaultTheme.box.text != defaultTheme.you.text {
		t.Error("the box and your bands don't share their fill and text colour")
	}
	if !(brightness(defaultTheme.youQueued.text) < brightness(defaultTheme.you.text) && brightness(defaultTheme.box.placeholder) < brightness(defaultTheme.box.text)) {
		t.Error("a queued band's text or the placeholder isn't dimmer than the text")
	}
}

func brightness(c color.Color) uint32 {
	r, g, b, _ := c.RGBA()
	return r + g + b
}

// Without the spaces that wrapping may drop.
func unspaced(s string) string { return strings.Join(strings.Fields(s), "") }
