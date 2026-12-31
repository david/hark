package main

import (
	"encoding/json/jsontext"
	"fmt"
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
	battery100 = "\U000F0079"
	battery90  = "\U000F0082"
	battery70  = "\U000F0080"
	battery50  = "\U000F007E"
	battery30  = "\U000F007C"
	battery10  = "\U000F007A"
)

type turns struct {
	m        *model
	position int64
}

func (f *turns) add(typ, data string) {
	f.position++
	f.m.events(client.Event{Event: api.Event{Position: f.position, Type: typ, Data: jsontext.Value(data), Metadata: jsontext.Value(`{"actor":"system"}`)}})
}

// turn runs a turn that ends with the context it used, after reporting the window if it is given.
func (f *turns) turn(used, window int64) {
	f.add("turn-started.v1", `{"messageIds":[]}`)
	if window > 0 {
		f.add("context-window-reported.v1", fmt.Sprintf(`{"contextWindow":%d}`, window))
	}
	f.add("turn-ended.v1", fmt.Sprintf(`{"reason":"completed","errors":[],"contextTokens":%d}`, used))
}

func TestTheStatusBarShowsHowMuchContextIsLeft(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &turns{m: m}
	if line := ansi.Strip(m.statusLine(80)); !strings.HasSuffix(line, "opus · "+battery100+" 100%") || !strings.HasSuffix(m.statusText(), "session s1 · connecting…   opus · context 100%") {
		t.Errorf("a new session: %q, %q", line, m.statusText())
	}
	f.turn(50000, 0)
	if line := ansi.Strip(m.statusLine(80)); !strings.Contains(line, battery100+" 100%") {
		t.Errorf("a session from before windows were reported: %q", line)
	}
	f.turn(100000, 1000000)
	if line := ansi.Strip(m.statusLine(80)); !strings.Contains(line, battery90+" 90%") {
		t.Errorf("100k of 1M: %q", line)
	}
	f.turn(700000, 0)
	if line := ansi.Strip(m.statusLine(80)); !strings.Contains(line, battery30+" 30%") {
		t.Errorf("700k of 1M, without reopening: %q", line)
	}
	f.add("context-replaced.v1", `{"content":{"runtimeSessionId":"r"}}`)
	f.add("turn-started.v1", `{"messageIds":[]}`)
	f.add("turn-ended.v1", `{"reason":"error","errors":["boom"],"contextTokens":0}`)
	if line := ansi.Strip(m.statusLine(80)); !strings.Contains(line, "30%") {
		t.Errorf("compacted, then a turn that failed before a request: %q", line)
	}
	f.turn(60000, 0)
	if line := ansi.Strip(m.statusLine(80)); !strings.Contains(line, battery90+" 94%") {
		t.Errorf("the turn after a compaction: %q", line)
	}
}

func TestTheContextSegmentTurnsAmberBelow30AndRedBelow10(t *testing.T) {
	for _, c := range []struct {
		used int64
		want string
	}{
		{700000, ""},
		{750000, colored.warning("x")},
		{950000, colored.failed("x")},
	} {
		m := testModel(t, &fakeAPI{})
		(&turns{m: m}).turn(c.used, 1000000)
		seg := m.context(true)
		switch {
		case c.want == "" && seg.paint != nil:
			t.Errorf("%d used: painted %q, want plain", c.used, seg.paint("x"))
		case c.want != "" && (seg.paint == nil || seg.paint("x") != c.want):
			t.Errorf("%d used: wrong colour", c.used)
		case c.want != "" && !strings.Contains(m.statusLine(80), seg.paint(seg.text)):
			t.Errorf("%d used: the status bar doesn't draw it coloured: %q", c.used, m.statusLine(80))
		}
	}
}

func TestTheModelAndTheContextSitAtTheRightAndANarrowBarDropsThemFirst(t *testing.T) {
	m := newModel(t.Context(), &fakeAPI{}, "hark-tui", api.Session{SessionID: sessionUUID, Model: "claude-opus-4-7"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(streamMsg{state: client.Live})
	right := "claude-opus-4-7 · " + battery100 + " 100%"
	gauge := battery100 + " 100%"
	id := idIcon + " " + sessionUUID
	for _, c := range []struct {
		width       int
		conn        string
		left, right string
	}{
		{80, "", id, right},
		{20, "", "", gauge},
		{5, "", "", ""},
		{40, "disconnected", "disconnected", right},
		{80, "disconnected", id + dotSep + "disconnected", right},
		{25, "disconnected", "disconnected", gauge},
		{15, "disconnected", "disconnected", ""},
		{10, "disconnected", "disconnec…", ""},
	} {
		m.conn = c.conn
		line := ansi.Strip(m.statusLine(c.width))
		want := c.left
		if c.right != "" {
			want += strings.Repeat(" ", c.width-ansi.StringWidth(c.left)-ansi.StringWidth(c.right)) + c.right
		}
		if line != want {
			t.Errorf("at %d columns, %q:\ngot  %q\nwant %q", c.width, c.conn, line, want)
		}
		if c.right != "" && !strings.Contains(line, strings.Repeat(" ", groupGap)+strings.Split(c.right, " ")[0]) {
			t.Errorf("at %d columns the groups are under %d columns apart: %q", c.width, groupGap, line)
		}
	}
	m.conn = ""
	if row := ansi.Strip(m.statusRow()); row != " "+id+strings.Repeat(" ", 100-2-ansi.StringWidth(id)-ansi.StringWidth(right))+right+" " {
		t.Errorf("the row doesn't keep a column free at each side: %q", row)
	}
}

func TestTheBatteryIsTheIconNearestThePercentage(t *testing.T) {
	for left, want := range map[int]string{
		100: battery100, 96: battery100, 95: battery90, 90: battery90, 85: battery90, 81: battery90, 80: battery70,
		70: battery70, 60: battery50, 50: battery50, 40: battery30, 30: battery30, 25: battery30, 21: battery30,
		20: battery10, 5: battery10, 0: battery10,
	} {
		if got := battery(left); got != want {
			t.Errorf("%d%%: got %U, want %U", left, []rune(got)[0], []rune(want)[0])
		}
	}
}

func TestATurnsLineShowsItsMetrics(t *testing.T) {
	metrics := conversation.Metrics{Elapsed: 40 * time.Second, Commands: 30 * time.Second, In: 1_234_567, Out: 380}
	for _, c := range []struct {
		it   *conversation.Item
		want string
	}{
		{&conversation.Item{Kind: conversation.TurnEnd, Reason: "completed", Metrics: metrics}, "· 40s · 38 tok/s · ↑ 1.2M · ↓ 380"},
		{&conversation.Item{Kind: conversation.TurnEnd, Reason: "interrupted", By: "user (hark-tui)", Metrics: metrics}, "· interrupted by you · 40s · 38 tok/s · ↑ 1.2M · ↓ 380"},
		{&conversation.Item{Kind: conversation.TurnEnd, Reason: "interrupted", By: "session abc", Metrics: conversation.Metrics{Elapsed: 12 * time.Second}}, "· interrupted by session abc · 12s"},
		{&conversation.Item{Kind: conversation.TurnEnd, Reason: "error", Errors: []string{"boom"}, Metrics: conversation.Metrics{Elapsed: 3 * time.Second}}, "✗ failed · 3s\n  boom"},
		{&conversation.Item{Kind: conversation.TurnEnd, Reason: "completed", Metrics: conversation.Metrics{Elapsed: 5 * time.Second, Commands: 5 * time.Second, In: 900, Out: 12}}, "· 5s · ↑ 900 · ↓ 12"},
		{&conversation.Item{Kind: conversation.TurnEnd, Reason: "completed"}, "· completed"},
	} {
		if got := plain.render(c.it, 80); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if got := ansi.Strip(colored.render(&conversation.Item{Kind: conversation.TurnEnd, Reason: "completed", Metrics: metrics}, 80)); got != " "+doneGlyph+"  40s (38 tok/s) · ↑ 1.2M ↓ 380" {
		t.Errorf("coloured: %q", got)
	}
}

func TestMetricsHaveCompactFormats(t *testing.T) {
	for got, want := range map[string]string{
		duration(380 * time.Millisecond): "380ms", duration(42 * time.Second): "42s", duration(65 * time.Second): "1m05s",
		duration(62*time.Minute + 5*time.Second): "1h02m",
		tokens(512):                              "512", tokens(3400): "3.4k", tokens(9960): "10k", tokens(34_499): "34k", tokens(999_600): "1M",
		tokens(1_234_567): "1.2M", tokens(12_300_000): "12M",
		rate(2.54): "2.5 tok/s", rate(3): "3 tok/s", rate(38.4): "38 tok/s",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestTheStatusBarIsGreyButAPaintedSegmentKeepsItsColour(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.conn = ""
	m.lifecycle(created("s1", ""), created("c1", "s1"), started("c1"))
	(&turns{m: m}).turn(750000, 1000000)
	line := m.statusLine(80)
	gauge := m.context(true)
	for _, want := range []string{
		colored.status(workersIcon + " 1 (1)"),
		colored.status("opus"),
		colored.status(" · "),
		colored.warning(gauge.text),
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the bar doesn't hold %q: %q", want, line)
		}
	}
	if colored.status("opus") == "opus" || strings.Contains(line, "\x1b[2m") {
		t.Errorf("the bar isn't grey, or is faint: %q", line)
	}
	if status := m.statusText(); status != "session s1   workers 1 (1) · opus · context 25%" {
		t.Errorf("the plain view: %q", status)
	}
}
