package main

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"hark/client"
)

const (
	clockIcon    = "\U000F0954"
	calendarIcon = "\U000F00ED"
)

var limitsNow = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func limitWindow(name string, utilization any, resets time.Time) string {
	return fmt.Sprintf(`{"name":%q,"utilization":%v,"resetsAt":%q}`, name, utilization, resets.Format(time.RFC3339))
}

func fiveHours(utilization any) string {
	return limitWindow("five_hour", utilization, limitsNow.Add(time.Hour))
}

func week(utilization any) string {
	return limitWindow("seven_day", utilization, limitsNow.Add(24*time.Hour))
}

func (m *model) reports(t *testing.T, windows ...string) {
	t.Helper()
	c, ok := lifecycle(client.Event{Type: "rate-limit-observed.v1", Data: jsontext.Value(`{"sessionId":"elsewhere","windows":[` + strings.Join(windows, ",") + `]}`)})
	if !ok {
		t.Fatal("the report was left out")
	}
	m.Update(changesMsg{changes: []change{c}})
}

func limitsModel(t *testing.T) *model {
	m := testModel(t, &fakeAPI{})
	m.conn = ""
	m.now = func() time.Time { return limitsNow }
	return m
}

func (m *model) assertLimits(t *testing.T, when, plain, drawn string) {
	t.Helper()
	wantPlain, right := "opus · context 100%", "opus · "+battery100+" 100%"
	if plain != "" {
		wantPlain = plain + strings.Repeat(" ", groupGap) + wantPlain
	}
	if status := m.statusText(); status != wantPlain {
		t.Errorf("%s: the plain status is %q, want %q", when, status, wantPlain)
	}
	want := drawn + strings.Repeat(" ", 80-ansi.StringWidth(drawn)-ansi.StringWidth(right)) + right
	if line := ansi.Strip(m.statusLine(80)); line != want {
		t.Errorf("%s: the drawn bar is %q, want %q", when, line, want)
	}
}

func TestTheStatusBarShowsHowMuchOfEachLimitTheLatestReportSaysIsUsed(t *testing.T) {
	m := limitsModel(t)
	m.assertLimits(t, "before any report", "", "")
	m.reports(t, fiveHours(0.42), week(0.18))
	m.assertLimits(t, "both limits", "5h 42% · week 18%", clockIcon+" 42% · "+calendarIcon+" 18%")
	m.reports(t, week(0.186), limitWindow("seven_day_opus", 0.9, limitsNow.Add(time.Hour)))
	m.assertLimits(t, "only the weekly one", "week 19%", calendarIcon+" 19%")
	m.reports(t, fiveHours(0))
	m.assertLimits(t, "only the 5-hour one, unused", "5h 0%", clockIcon+" 0%")
	m.reports(t, fiveHours(`"none"`), `{"name":"seven_day","utilization":0.5,"resetsAt":"none"}`)
	m.assertLimits(t, "a utilization and a reset that weren't given", "week 50%", calendarIcon+" 50%")
	m.reports(t)
	m.assertLimits(t, "no limits", "", "")
	if len(m.tally) != 0 {
		t.Errorf("a report counted as a session: %v", m.tally)
	}
}

func TestALimitTurnsAmberFrom70AndRedFrom90PercentUsed(t *testing.T) {
	for used, want := range map[string]paint{
		"0.69": colored.status, "0.7": colored.warning, "0.89": colored.warning, "0.9": colored.failed, "1": colored.failed,
	} {
		m := limitsModel(t)
		m.reports(t, fiveHours(used), week(used))
		var utilization float64
		fmt.Sscan(used, &utilization)
		for _, icon := range []string{clockIcon, calendarIcon} {
			if text := fmt.Sprintf("%s %.0f%%", icon, utilization*100); !strings.Contains(m.statusLine(80), want(text)) {
				t.Errorf("%s used: %q isn't in its colour in %q", used, text, m.statusLine(80))
			}
		}
	}
}

func TestALimitIsHiddenOnceItsResetPassesWithNothingElseHappening(t *testing.T) {
	m := limitsModel(t)
	now := limitsNow
	m.now = func() time.Time { return now }
	m.reports(t, fiveHours(0.42), week(0.18))
	if m.awaitReset() == nil {
		t.Fatal("nothing waits for the reset")
	}
	now = limitsNow.Add(time.Hour)
	if _, cmd := m.Update(limitsTick(m.limitsID)); cmd == nil {
		t.Error("nothing waits for the weekly reset")
	}
	if want := "status: week 18%   opus"; !strings.Contains(m.snapshot, want) {
		t.Errorf("the screen after the 5-hour reset lacks %q:\n%s", want, m.snapshot)
	}
	now = limitsNow.Add(24 * time.Hour)
	m.Update(limitsTick(m.limitsID))
	if !strings.Contains(m.snapshot, "status: opus") || m.awaitReset() != nil {
		t.Errorf("the screen after both resets:\n%s", m.snapshot)
	}
}

func TestTheStatusBarsPassingTextsComeAfterTheLimitsAndTheSessionCount(t *testing.T) {
	m := limitsModel(t)
	m.lifecycle(created("s1", ""), created("c1", "s1"))
	m.reports(t, fiveHours(0.42), week(0.18))
	m.conn, m.atEnd, m.seen = "offline", false, m.conv.Revision()+1
	m.holdNotice("copied")
	if status, want := m.statusText(), "5h 42% · week 18% · sessions 1 · offline · ↓ new messages (End) · copied   workers 1 · opus · context 100%"; status != want {
		t.Errorf("got  %q\nwant %q", status, want)
	}
}

func TestANarrowStatusBarDropsLimitsSessionsWorkersModelThenContext(t *testing.T) {
	m := limitsModel(t)
	m.session.Model = "claude-opus-4-7"
	m.lifecycle(created("s1", ""), created("c1", "s1"))
	m.reports(t, fiveHours(0.42), week(0.18))
	parts := map[string]string{
		"sessions": sessionsIcon + " 1", "workers": workersIcon + " 1", "5h": clockIcon + " 42%", "week": calendarIcon + " 18%",
		"model": "claude-opus-4-7", "context": battery100 + " 100%",
	}
	stages := [][]string{
		{"5h", "week", "sessions", "workers", "model", "context"}, {"sessions", "workers", "model", "context"},
		{"workers", "model", "context"}, {"model", "context"}, {"context"}, {},
	}
	stage := 0
	for width := 80; width >= 0; width-- {
		line := ansi.Strip(m.statusLine(width))
		if ansi.StringWidth(line) > width {
			t.Errorf("at %d columns the bar is too wide: %q", width, line)
		}
		shows := func(names []string) bool {
			shown := 0
			for _, part := range parts {
				if strings.Contains(line, part) {
					shown++
				}
			}
			for _, name := range names {
				if !strings.Contains(line, parts[name]) {
					return false
				}
			}
			return shown == len(names)
		}
		if !shows(stages[stage]) {
			if stage++; stage == len(stages) || !shows(stages[stage]) {
				t.Fatalf("at %d columns, after %v: %q", width, stages[stage-1], line)
			}
		}
	}
	if stage != len(stages)-1 {
		t.Errorf("the bar never got past %v", stages[stage])
	}
}

// limitTurns makes the fake claude's turns, each reporting the windows given, which reset after the given times.
func (s *testServer) limitTurns(t *testing.T, turns ...map[string]limit) {
	t.Helper()
	t.Setenv("FAKE_CLAUDE_DIR", s.dir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(s.dir, "claude-config"))
	var script strings.Builder
	for _, turn := range turns {
		var windows []string
		for name, l := range turn {
			windows = append(windows, fmt.Sprintf(`%q:{"utilization":%v,"resetsAt":%d,"status":"allowed"}`, name, float64(l.used)/100, l.reset.Unix()))
		}
		fmt.Fprintf(&script, `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"seven_day","unifiedWindows":{%s}},"session_id":""}`+"\n", strings.Join(windows, ","))
		script.WriteString(`{"type":"result","subtype":"success","is_error":false,"duration_api_ms":0,"num_turns":1,"result":"","stop_reason":"end_turn","session_id":"","total_cost_usd":0,"usage":{"input_tokens":0,"output_tokens":0},"modelUsage":{}}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(s.dir, "script.jsonl"), []byte(script.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEveryOpenWindowShowsTheLimitsAnySessionReports(t *testing.T) {
	s := startServer(t, false)
	later := time.Now().Add(time.Hour)
	s.limitTurns(t,
		map[string]limit{"five_hour": {42, later}, "seven_day": {18, later}},
		map[string]limit{"seven_day": {19, later}},
		map[string]limit{"five_hour": {43, later}, "seven_day": {20, later}},
	)
	c := s.client()
	idle := s.newSession(c, "reply hi\n")
	reporting, err := c.NewSession(t.Context(), client.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	turn := func() {
		t.Helper()
		if _, err := c.Send(t.Context(), reporting, "hi"); err != nil {
			t.Fatal(err)
		}
	}
	open := attach(t, s.env(), idle)
	open.waitFor(t, "status: sessions 2   scripted · context 100%")
	turn()
	open.waitFor(t, "status: 5h 42% · week 18% · sessions 2   scripted · context 100%")
	attach(t, s.env(), idle).waitFor(t, "5h 42% · week 18% · sessions 2   scripted")
	turn()
	open.waitFor(t, "status: week 19% · sessions 2   scripted · context 100%")
	s.await(reporting, "turn-ended", 2)

	s.shutdown()
	s.start()
	c = s.client()
	fresh := attach(t, s.env(), idle)
	fresh.waitFor(t, "status: sessions 2   scripted · context 100%")
	turn()
	fresh.waitFor(t, "status: 5h 43% · week 20% · sessions 2   scripted · context 100%")
	open.waitFor(t, "5h 43% · week 20%")
	fresh.mu.Lock()
	defer fresh.mu.Unlock()
	for _, shown := range fresh.shown {
		if strings.Contains(shown, "19%") {
			t.Errorf("a window opened after the restart showed an earlier report:\n%s", shown)
		}
	}
}

func TestAnIdleWindowHidesALimitWhenItResets(t *testing.T) {
	s := startServer(t, false)
	s.limitTurns(t, map[string]limit{"five_hour": {42, time.Now().Add(5 * time.Second)}, "seven_day": {18, time.Now().Add(time.Hour)}})
	c := s.client()
	id, err := c.NewSession(t.Context(), client.NewSession{Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), id)
	if _, err := c.Send(t.Context(), id, "hi"); err != nil {
		t.Fatal(err)
	}
	a.waitFor(t, "5h 42% · week 18%")
	s.await(id, "turn-ended", 1)
	a.waitFor(t, "status: week 18% · sessions 1   opus")
}
