package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/david/hark/hark-client/conversation"
)

const (
	bullet = "·"
	dotSep = " " + bullet + " "
)

// turnWords is a turn end's line without its icon: how it ended, unless it completed, which its flag says, then its
// metrics. A metric that isn't known is left out. The plain style has no time, and a bullet between the two counts.
func (s styles) turnWords(it *conversation.Item) string {
	var how string
	switch it.Reason {
	case "completed":
	case "interrupted":
		how = "interrupted by " + byWhom(it.By)
	default:
		how = "failed"
	}
	elapsed, perSecond, in, out := metrics(it.Metrics)
	if how == "" && elapsed == "" && in == "" {
		how = "completed"
	}
	if !s.ansi {
		return dotted(how, elapsed, perSecond, in, out)
	}
	if perSecond != "" {
		elapsed += " (" + perSecond + ")"
	}
	return dotted(s.clock.stamp(it.At), elapsed, how, strings.TrimSpace(in+" "+out))
}

func dotted(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), dotSep)
}

func byWhom(by string) string {
	if by == "user" || strings.HasPrefix(by, "user (") {
		return "you"
	}
	return by
}

// The rate is over the turn's time without its commands, the time the model was working.
func metrics(m conversation.Metrics) (elapsed, perSecond, in, out string) {
	if m.Elapsed > 0 {
		elapsed = duration(m.Elapsed)
		if working := m.Elapsed - m.Commands; working > 0 && m.Out > 0 {
			perSecond = rate(float64(m.Out) / working.Seconds())
		}
	}
	if m.In > 0 || m.Out > 0 {
		in, out = "↑ "+tokens(m.In), "↓ "+tokens(m.Out)
	}
	return elapsed, perSecond, in, out
}

// duration is 380ms under a second, 42s under a minute, 1m05s under an hour, then 1h02m.
func duration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		s := int(d.Seconds())
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	}
	m := int(d.Minutes())
	return fmt.Sprintf("%dh%02dm", m/60, m%60)
}

// callCost is a call's time, with a decimal under 10 seconds, and the estimate of its tokens; "" when unknown.
func callCost(c conversation.Cost) (took, added string) {
	switch {
	case c.Time >= time.Second && c.Time < 10*time.Second:
		took = fmt.Sprintf("%.1fs", c.Time.Truncate(100*time.Millisecond).Seconds())
	case c.Time > 0:
		took = duration(c.Time)
	}
	if c.Tokens > 0 {
		added = estimate(c.Tokens)
	}
	return took, added
}

// estimate is <00.1k, ~00.7k, ~13.2k, ~123.4k or ~01.2M: as wide for nearly every call, so that a band's line up.
func estimate(n int64) string {
	tenths, unit := (n+50)/100, "k"
	if tenths >= 10_000 {
		tenths, unit = (n+50_000)/100_000, "M"
	}
	if tenths == 0 {
		return "<00.1k"
	}
	return fmt.Sprintf("~%02d.%d%s", tenths/10, tenths%10, unit)
}

func rate(perSecond float64) string {
	if perSecond < 10 {
		return trimZero(fmt.Sprintf("%.1f", perSecond)) + " tok/s"
	}
	return fmt.Sprintf("%d tok/s", int(math.Round(perSecond)))
}

// tokens is 512, 3.4k, 34k, 1.2M or 12M.
func tokens(n int64) string {
	f := float64(n)
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 9950:
		return trimZero(fmt.Sprintf("%.1f", f/1e3)) + "k"
	case n < 999_500:
		return fmt.Sprintf("%dk", int(math.Round(f/1e3)))
	case n < 9_950_000:
		return trimZero(fmt.Sprintf("%.1f", f/1e6)) + "M"
	}
	return fmt.Sprintf("%dM", int(math.Round(f/1e6)))
}

func trimZero(s string) string {
	return strings.TrimSuffix(s, ".0")
}

// The batteries of Material Design in Nerd Fonts, full first.
var batteries = []struct {
	level int
	icon  string
}{{100, "\U000F0079"}, {90, "\U000F0082"}, {70, "\U000F0080"}, {50, "\U000F007E"}, {30, "\U000F007C"}, {10, "\U000F007A"}}

// battery is the icon nearest the percentage; halfway between two, the emptier one, so it warns sooner.
func battery(left int) string {
	best := batteries[0]
	for _, b := range batteries[1:] {
		if abs(left-b.level) <= abs(left-best.level) {
			best = b
		}
	}
	return best.icon
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
