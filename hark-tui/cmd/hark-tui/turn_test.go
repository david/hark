package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/conversation"
)

var turnMetrics = conversation.Metrics{Elapsed: 5 * time.Second, In: 110, Out: 20}

func turnEnd(reason string, m conversation.Metrics) *conversation.Item {
	it := &conversation.Item{Kind: conversation.TurnEnd, Reason: reason, Metrics: m, At: time.Date(2026, 12, 22, 14, 5, 59, 0, time.UTC)}
	switch reason {
	case "interrupted":
		it.By = "user"
	case "error":
		it.Errors = []string{"boom"}
	}
	return it
}

func turnRows(s styles, it *conversation.Item, width int) []string {
	return strings.Split(ansi.Strip(s.render(it, width)), "\n")
}

func TestATurnsEndLineStartsWithWhenItEndedThenItsDurationAndRate(t *testing.T) {
	const when = "12/22/2026 · 2:05 PM"
	timeless := turnEnd("completed", turnMetrics)
	timeless.At = time.Time{}
	for name, c := range map[string]struct {
		it   *conversation.Item
		want []string
	}{
		"completed":            {turnEnd("completed", turnMetrics), []string{" " + doneGlyph + "  " + when + " · 5s (4 tok/s) · ↑ 110 ↓ 20"}},
		"interrupted":          {turnEnd("interrupted", turnMetrics), []string{" " + stoppedGlyph + "  " + when + " · 5s (4 tok/s) · interrupted by you · ↑ 110 ↓ 20"}},
		"failed":               {turnEnd("error", turnMetrics), []string{" " + failedGlyph + "  " + when + " · 5s (4 tok/s) · failed · ↑ 110 ↓ 20", "    boom"}},
		"any other reason":     {turnEnd("refusal", turnMetrics), []string{" " + failedGlyph + "  " + when + " · 5s (4 tok/s) · failed · ↑ 110 ↓ 20"}},
		"no rate":              {turnEnd("completed", conversation.Metrics{Elapsed: 5 * time.Second}), []string{" " + doneGlyph + "  " + when + " · 5s"}},
		"no rate, interrupted": {turnEnd("interrupted", conversation.Metrics{Elapsed: 5 * time.Second, In: 110}), []string{" " + stoppedGlyph + "  " + when + " · 5s · interrupted by you · ↑ 110 ↓ 0"}},
		"no duration":          {turnEnd("completed", conversation.Metrics{In: 110, Out: 20}), []string{" " + doneGlyph + "  " + when + " · ↑ 110 ↓ 20"}},
		"nothing known":        {turnEnd("completed", conversation.Metrics{}), []string{" " + doneGlyph + "  " + when + " · completed"}},
		"interrupted, nothing": {turnEnd("interrupted", conversation.Metrics{}), []string{" " + stoppedGlyph + "  " + when + " · interrupted by you"}},
		"no time":              {timeless, []string{" " + doneGlyph + "  5s (4 tok/s) · ↑ 110 ↓ 20"}},
	} {
		if got := turnRows(inUTC(), c.it, 100); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	if raw := inUTC().render(turnEnd("completed", turnMetrics), 100); raw != colored.dim(" "+doneGlyph+"  "+when+" · 5s (4 tok/s) · ↑ 110 ↓ 20") {
		t.Errorf("the line lost its colour: %q", raw)
	}
	if got, want := plain.render(turnEnd("interrupted", turnMetrics), 100), "· interrupted by you · 5s · 4 tok/s · ↑ 110 · ↓ 20"; got != want {
		t.Errorf("the plain view: got %q, want %q", got, want)
	}
	for _, it := range []*conversation.Item{
		{Kind: conversation.Notice, Text: "context compacted", At: time.Now()},
		{Kind: conversation.Notice, Text: "session killed by user", At: time.Now()},
	} {
		if got, want := turnRows(inUTC(), it, 100), " ·  "+it.Text; got[0] != want {
			t.Errorf("a notice got %q, want %q", got[0], want)
		}
	}
}

func TestTuiTomlsFormatAppliesToAMessagesTimeAndTheTurnsEndLine(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.styles.clock.format = "%Y-%m-%d %H:%M:%S"
	at := func(e client.Event, recorded string) client.Event {
		e.RecordedAt = recorded
		return e
	}
	var e events
	e.add("turn-started.v1", `{"messageIds":["m1"]}`).add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	started, ended := e.list[0], e.list[1]
	started.Position, ended.Position = 2, 3
	m.events(at(received(1, "m1", "hi"), "2026-12-22T14:05:00Z"), at(started, "2026-12-22T14:05:01Z"), at(ended, "2026-12-22T14:05:09Z"))
	got := ansi.Strip(strings.Join(m.lines, "\n"))
	for _, want := range []string{" 2026-12-22 14:05:00█", " " + doneGlyph + "  2026-12-22 14:05:09 · 9s"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

func TestANarrowWindowDrawsTurnEndsWithoutOverflowing(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	long := conversation.Metrics{Elapsed: 40 * time.Minute, In: 1_234_567, Out: 98_765}
	for width := range 61 {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		// A failed turn's line wraps; the others are cut by the view, as any long one is.
		for _, row := range turnRows(inUTC(), turnEnd("error", long), width) {
			if width >= 8 && ansi.StringWidth(row) > width {
				t.Errorf("at %d, a failed turn's row is %d wide: %q", width, ansi.StringWidth(row), row)
			}
		}
	}
	for i, reason := range []string{"completed", "interrupted", "error"} {
		e := events{position: int64(i)}
		e.add("turn-ended.v1", `{"reason":"`+reason+`","errors":["boom"],"usage":{"inputTokens":1234567,"outputTokens":98765}}`)
		e.list[0].RecordedAt = "2026-12-22T14:05:00Z"
		m.events(e.list[0])
	}
	for width := range 61 {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		for _, row := range strings.Split(m.view.View(), "\n") {
			if width >= 1 && ansi.StringWidth(row) > width {
				t.Errorf("at %d, the view has a row %d wide: %q", width, ansi.StringWidth(row), ansi.Strip(row))
			}
		}
	}
}
