package main

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"hark/client"
)

// A limit is one window of the subscription's limits. A zero reset isn't known.
type limit struct {
	used  int
	reset time.Time
}

// limits is the latest report of the subscription's limits, by the name Claude Code gives each window. It has every
// limit there is, so a report replaces the one before it whole: some accounts have no 5-hour limit.
type limits map[string]limit

// maxLimitWait is the longest a limit is trusted to a timer: timers stand still while the machine is suspended.
const maxLimitWait = time.Minute

type limitsTick int

// Material Design's clock and calendar in Nerd Fonts.
const (
	fiveHourIcon = "\U000F0954"
	weekIcon     = "\U000F00ED"
)

func limitsOf(e client.Event) limits {
	var data struct {
		Windows []struct {
			Name        string `json:"name"`
			Utilization any    `json:"utilization"`
			ResetsAt    string `json:"resetsAt"`
		} `json:"windows"`
	}
	l := limits{}
	if json.Unmarshal(e.Data, &data) != nil {
		return l
	}
	for _, w := range data.Windows {
		used, ok := w.Utilization.(float64)
		if !ok {
			continue
		}
		reset, _ := time.Parse(time.RFC3339, w.ResetsAt)
		l[w.Name] = limit{int(math.Round(used * 100)), reset}
	}
	return l
}

// current says whether a limit still holds: once it resets, how much of it is used isn't known until the next report.
func (l limit) current(now time.Time) bool {
	return l.reset.IsZero() || now.Before(l.reset)
}

func (m *model) observed(l limits) tea.Cmd {
	m.limits = l
	m.limitsID++
	return m.awaitReset()
}

// awaitReset redraws the bar when the next limit resets, as nothing else may happen in an idle session.
func (m *model) awaitReset() tea.Cmd {
	now := m.now()
	wait := maxLimitWait
	pending := false
	for _, l := range m.limits {
		if !l.reset.IsZero() && l.current(now) {
			wait, pending = min(wait, l.reset.Sub(now)), true
		}
	}
	if !pending {
		return nil
	}
	id := m.limitsID
	return tea.Tick(wait, func(time.Time) tea.Msg { return limitsTick(id) })
}

func (m *model) limitsDue(msg limitsTick) tea.Cmd {
	if int(msg) != m.limitsID {
		return nil
	}
	return m.awaitReset()
}

// limitSegment is how much of a limit is used, unlike the context, which shows what is left: amber from 70%, red from
// 90%, and nothing when there is no such limit. The plain status names it instead of drawing its icon.
func (m *model) limitSegment(window, name, icon string, drawn bool) segment {
	s := segment{rank: limitsRank, right: true}
	l, ok := m.limits[window]
	if !ok || !l.current(m.now()) {
		return s
	}
	if !drawn {
		s.text = fmt.Sprintf("%s %d%%", name, l.used)
		return s
	}
	s.text = fmt.Sprintf("%s %d%%", icon, l.used)
	switch {
	case l.used >= 90:
		s.paint = colored.failed
	case l.used >= 70:
		s.paint = colored.warning
	}
	return s
}
