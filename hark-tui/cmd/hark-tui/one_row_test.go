package main

import (
	"encoding/json/jsontext"
	"errors"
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

var twoOhFive = time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)

func shortClock() styles {
	s := inUTC()
	s.clock.format = "%H:%M"
	return s
}

func shortClockModel(t *testing.T, a serverAPI, width int) *model {
	t.Helper()
	m := testModel(t, a)
	m.styles = shortClock()
	m.now = func() time.Time { return twoOhFive }
	m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
	return m
}

func receivedAt(position int64, id, text string) client.Event {
	e := received(position, id, text)
	e.RecordedAt = twoOhFive.Format(time.RFC3339)
	return e
}

func strippedRows(drawn string) []string { return strings.Split(ansi.Strip(drawn), "\n") }

func atTwoOhFive(it *conversation.Item) *conversation.Item {
	it.At = twoOhFive
	return it
}

func TestAShortMessageIsOneRowWithItsTimeAtTheRight(t *testing.T) {
	raw := shortClock().render(atTwoOhFive(mine("go ahead and land it")), 40)
	want := []string{
		strings.Repeat("▅", 40),
		"█" + bandIcon + "  go ahead and land it" + strings.Repeat(" ", 10) + "14:05█",
		strings.Repeat("▀", 40),
	}
	if got := strippedRows(raw); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	row := strings.Split(raw, "\n")[1]
	if !strings.Contains(row, bandIcon+"  ") {
		t.Errorf("the icon and its spaces aren't drawn together: %q", row)
	}
	icon, text, stamp := fgBefore(t, row, bandIcon), fgBefore(t, row, "go ahead"), fgBefore(t, row, "14:05")
	if icon != stamp || icon == text {
		t.Errorf("the icon is %q, the text %q and the time %q; want the icon's and the time's the same", icon, text, stamp)
	}
}

func TestAShortQueuedMessageSaysSoBeforeItsTime(t *testing.T) {
	it := atTwoOhFive(mine("more"))
	it.Queued = true
	rows := strippedRows(shortClock().render(it, 40))
	if want := "█" + bandIcon + "  more" + strings.Repeat(" ", 17) + "queued · 14:05█"; len(rows) != 3 || rows[1] != want {
		t.Errorf("got %q, want the row %q", rows, want)
	}
}

func TestAMessageThatDoesntFitOneRowKeepsItsFooter(t *testing.T) {
	image := atTwoOhFive(mine("see [image 1]"))
	image.Images = []api.ReceivedImage{{Number: 1, ID: "a"}}
	other := atTwoOhFive(mine("long enough to need two"))
	other.From = "session:abc"
	for name, c := range map[string]struct {
		it         *conversation.Item
		rows       int
		text, icon string
		title      string
	}{
		"too long":              {atTwoOhFive(mine("this text is too long for its time")), 5, "this text is too long for its time", bandIcon, ""},
		"several lines":         {atTwoOhFive(mine("a\nb")), 6, "a", bandIcon, ""},
		"an image":              {image, 5 + thumbGap + thumbRows, "see [image 1]", bandIcon, ""},
		"another session's":     {other, 5 + titleRows, "long enough to need two", noticeIcon, ""},
		"a subagent's turn end": {atTwoOhFive(notified(finished("completed"))), 5, `Subagent "helper two" turn finished`, noticeIcon, "helper two"},
	} {
		rows := strippedRows(shortClock().draw(c.it, 40, nil, c.title))
		first := 1
		if c.it == other {
			first += titleRows
		}
		if len(rows) != c.rows || inside(rows[first]) != c.text || inside(rows[len(rows)-3]) != "" || inside(rows[len(rows)-2]) != c.icon+"  14:05" {
			t.Errorf("%s: got %q", name, rows)
		}
	}
}

func TestAMessageSwitchesLayoutWhereItsTimeStopsFitting(t *testing.T) {
	// The edges, the icon and its spaces, the text, the gap and the time.
	const text = "go 移動 ahead"
	fits := 2 + 3 + ansi.StringWidth(text) + 2 + 5
	m := shortClockModel(t, &fakeAPI{}, fits)
	m.events(receivedAt(1, "m1", text))
	for _, c := range []struct{ width, rows int }{{fits, 3}, {fits - 1, 5}, {fits, 3}, {fits + 30, 3}, {fits - 1, 5}} {
		m.Update(tea.WindowSizeMsg{Width: c.width, Height: 24})
		rows := m.newest(t)
		if len(rows) != c.rows {
			t.Errorf("at %d: got %d rows, want %d: %q", c.width, len(rows), c.rows, rows)
		}
		for _, row := range rows {
			if ansi.StringWidth(row) != c.width {
				t.Errorf("at %d, a row is %d wide: %q", c.width, ansi.StringWidth(row), row)
			}
		}
	}
}

func TestAShortMessageNeverOverflowsANarrowWindow(t *testing.T) {
	for _, queued := range []bool{false, true} {
		it := atTwoOhFive(mine("hi"))
		it.Queued = queued
		for width := range 40 {
			sending := pendingLine(shortClock(), &pendingSend{text: "hi", sentAt: twoOhFive}, queued, width)
			arrived := shortClock().render(it, width)
			if a, b := strings.Count(sending, "\n"), strings.Count(arrived, "\n"); a != b {
				t.Errorf("at %d, queued %v: %d rows while sending, %d once it arrived", width, queued, a+1, b+1)
			}
			for _, row := range append(strippedRows(sending), strippedRows(arrived)...) {
				if ansi.StringWidth(row) != max(width, 3) {
					t.Errorf("at %d, a row is %d wide: %q", width, ansi.StringWidth(row), row)
				}
			}
		}
	}
}

func TestASentMessageTurnsItsIconAndKeepsItsHeightWhenItsTimeAppears(t *testing.T) {
	const text = "go ahead"
	timed := 2 + 3 + len(text) + 2 + 5
	queued := timed + len("queued") + ansi.StringWidth(dotSep)
	for _, running := range []bool{false, true} {
		for width := timed - 2; width <= queued+2; width++ {
			m := shortClockModel(t, &fakeAPI{id: "m1"}, width)
			fits := width >= timed
			end := "14:05█"
			if running {
				m.events((&events{}).add("turn-started.v1", `{"messageIds":[]}`).list...)
				fits, end = width >= queued, "queued · 14:05█"
			}
			send := m.enter(text)
			m.Update(m.spin.Tick())
			sending := m.newest(t)
			if fits != (len(sending) == 3) || !strings.HasPrefix(sending[len(sending)-2], "█"+workingFrames[1]+" ") {
				t.Errorf("running %v at %d: sending: got %q, want one row: %v", running, width, sending, fits)
			}
			m.events(receivedAt(2, "m1", text))
			m.Update(result(send))
			if len(m.pending) != 0 {
				t.Fatal("still being sent")
			}
			arrived := m.newest(t)
			if len(arrived) != len(sending) {
				t.Errorf("running %v at %d: %d rows while sending, %d once it arrived", running, width, len(sending), len(arrived))
			}
			if fits && arrived[1] != "█"+bandIcon+"  "+text+strings.Repeat(" ", width-4-len(text)-ansi.StringWidth(end))+end {
				t.Errorf("running %v at %d: arrived: %q", running, width, arrived[1])
			}
		}
	}
}

func TestAShortMessageThatCouldntBeSentKeepsItsFooterAndSaysWhy(t *testing.T) {
	m := shortClockModel(t, &fakeAPI{err: errors.New("boom")}, 40)
	send := m.enter("hello")
	if rows := m.newest(t); len(rows) != 3 {
		t.Fatalf("set up: sending: %q", rows)
	}
	m.Update(result(send))
	var got []string
	for _, row := range m.newest(t) {
		got = append(got, inside(row))
	}
	want := []string{"hello", "", "boom", bandIcon + "  not sent"}
	if len(got) != 6 || !slices.Equal(got[1:5], want) {
		t.Errorf("got %q, want %q between the edges", got, want)
	}
}

func TestACopyOfOneRowMessagesHoldsOnlyTheirText(t *testing.T) {
	// Rows: an edge, "█i  alpha beta … 14:05█", an edge, a blank line, then the same for 移動 delta.
	for name, c := range map[string]struct {
		x0, y0, x1, y1 int
		want           string
	}{
		"across the row":                {0, 1, 39, 1, "alpha beta"},
		"backwards":                     {39, 1, 0, 1, "alpha beta"},
		"the whole band":                {0, 0, 39, 2, "alpha beta"},
		"from inside the icon":          {2, 1, 8, 1, "alpha"},
		"from inside the text":          {10, 1, 39, 1, "beta"},
		"to inside the time":            {4, 1, 36, 1, "alpha beta"},
		"within the text":               {5, 1, 7, 1, "lph"},
		"only the icon":                 {1, 1, 3, 1, ""},
		"only the time":                 {34, 1, 38, 1, ""},
		"across both":                   {0, 0, 39, 6, "alpha beta\n\n移動 delta"},
		"text to the second's text":     {10, 1, 7, 5, "beta\n\n移動"},
		"time to the second's icon":     {35, 1, 1, 5, ""},
		"icon to the second's time":     {1, 1, 36, 5, "alpha beta\n\n移動 delta"},
		"past the last message's edges": {4, 5, 39, 6, "移動 delta"},
	} {
		m := shortClockModel(t, &fakeAPI{}, 40)
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		m.events(receivedAt(1, "m1", "alpha beta"), receivedAt(2, "m2", "移動 delta"))
		if !strings.HasSuffix(ansi.Strip(m.lines[5]), "14:05█") {
			t.Fatalf("set up: %q", ansi.Strip(m.lines[5]))
		}
		dragCopy(t, m, c.x0, c.y0, c.x1, c.y1)
		if want := copies(c.want); !slices.Equal(copied, want) {
			t.Errorf("%s: copied %q, want %q", name, copied, want)
		}
	}
}

func TestACopyOfAOneRowMessageBeingSentOrQueuedHoldsOnlyItsText(t *testing.T) {
	m := shortClockModel(t, &fakeAPI{id: "m2"}, 40)
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.events((&events{}).add("turn-started.v1", `{"messageIds":[]}`).list...)
	m.events(receivedAt(2, "m1", "first one"))
	m.enter("second one")
	top := slices.IndexFunc(m.lines, func(l string) bool { return strings.HasPrefix(ansi.Strip(l), "▅") })
	dragCopy(t, m, 0, top, 39, top+6)
	if want := []string{"first one\n\nsecond one"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func TestACopyAcrossOneRowAndTallMessagesHoldsOnlyTheirText(t *testing.T) {
	m := shortClockModel(t, &fakeAPI{}, 40)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 60})
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.events(receivedAt(1, "m1", "short"), receivedAt(2, "m2", `two\nlines`),
		client.Event{Event: api.Event{Position: 3, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"m3","from":"session:abc","text":"theirs"}`)}},
		receivedAt(4, "m4", "last"))
	dragCopy(t, m, 0, 0, 39, m.ends[3]-1)
	if want := []string{"short\n\ntwo\nlines\n\ntheirs\n\nlast"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func TestAShortMessageFromAnotherSessionIsOneRowInItsColours(t *testing.T) {
	it := atTwoOhFive(notified("hi there\n"))
	raw := shortClock().draw(it, 50, nil, "planner")
	rows := strippedRows(raw)
	if want := oneRow(noticeIcon, `Session "planner"  hi there`, "14:05", 50); len(rows) != 3 || rows[1] != want {
		t.Fatalf("got %q, want the row %q", rows, want)
	}
	row := strings.Split(raw, "\n")[1]
	if !strings.Contains(row, purpleFill) || fgBefore(t, row, "Session") != purpleText || fgBefore(t, row, noticeIcon) != purpleFoot || fgBefore(t, row, "14:05") != purpleFoot {
		t.Errorf("the row isn't in the session's colours: %q", row)
	}
}

func TestATurnEndNoticeIsOneRowWithItsMetricsUntilTheyDontFit(t *testing.T) {
	const sentence, details = "Subagent finished its turn", "14:05 · 1m19s · ↑ 7.8k ↓ 1.6k"
	it := atTwoOhFive(notified(costing(finished("completed"), `79279`, `{"in":7797,"out":1633}`)))
	fits := 2 + 3 + len(sentence) + 2 + ansi.StringWidth(details)
	top, bottom := strings.Repeat("▅", fits), strings.Repeat("▀", fits)
	if got, want := strippedRows(shortClock().render(it, fits)), []string{top, oneRow(noticeIcon, sentence, details, fits), bottom}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	rows := strippedRows(shortClock().render(it, fits-1))
	if len(rows) != 5 || inside(rows[1]) != sentence || inside(rows[2]) != "" || inside(rows[3]) != noticeIcon+"  "+details {
		t.Errorf("a column narrower: got %q", rows)
	}
}

func TestANoticeOfAFailedTurnWithAnErrorKeepsItsFooter(t *testing.T) {
	var got []string
	for _, row := range strippedRows(shortClock().render(atTwoOhFive(notified(finished("error", "boom"))), 100)) {
		got = append(got, inside(row))
	}
	if want := []string{"Subagent's turn failed", "", "boom", noticeIcon + "  14:05"}; len(got) != 6 || !slices.Equal(got[1:5], want) {
		t.Errorf("got %q, want %q between the edges", got, want)
	}
}

func TestACopyOfAnotherSessionsOneRowMessageHoldsOnlyWhatItSays(t *testing.T) {
	// █i  Session "移動 plan"  hi there … 14:05█: the text starts in column 25.
	const sentence = "Subagent \"移動 plan\" turn finished"
	notice := costing(finished("completed"), `79279`, `{"in":7797,"out":1633}`)
	for name, c := range map[string]struct {
		event  client.Event
		x0, x1 int
		want   string
	}{
		"across the row":           {fromSession(1, "m1", "hi there\n"), 0, 79, "hi there"},
		"backwards":                {fromSession(1, "m1", "hi there\n"), 79, 0, "hi there"},
		"from inside the name":     {fromSession(1, "m1", "hi there"), 10, 79, "hi there"},
		"from inside the text":     {fromSession(1, "m1", "hi there"), 28, 79, "there"},
		"to inside the time":       {fromSession(1, "m1", "hi there"), 0, 76, "hi there"},
		"to inside the text":       {fromSession(1, "m1", "hi there"), 0, 26, "hi"},
		"only the name":            {fromSession(1, "m1", "hi there"), 0, 15, ""},
		"only the time":            {fromSession(1, "m1", "hi there"), 75, 79, ""},
		"a notice":                 {fromChild(1, "m1", notice), 0, 79, sentence},
		"a notice, to its metrics": {fromChild(1, "m1", notice), 4, 70, sentence},
	} {
		m := shortClockModel(t, &fakeAPI{}, 80)
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		m.events(c.event)
		m.Update(titleMsg{"abc", "移動 plan"})
		if m.ends[0] != 3 {
			t.Fatalf("%s: set up: not one row: %q", name, m.block(t))
		}
		dragCopy(t, m, c.x0, 1, c.x1, 1)
		if want := copies(c.want); !slices.Equal(copied, want) {
			t.Errorf("%s: copied %q, want %q", name, copied, want)
		}
	}
}
