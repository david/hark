package main

import (
	"strings"
	"testing"
	"time"
)

func TestRunCheckStopsAtTheTimeout(t *testing.T) {
	start := time.Now()
	r := runCheck("echo partial >&2; sleep 60 & sleep 60", t.TempDir(), 200*time.Millisecond)
	if r.ExitCode != exitTimedOut || !r.broken() || !strings.Contains(r.Error, "timed out after 200ms") || !strings.Contains(r.Error, "partial") {
		t.Errorf("got %+v", r)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestRunCheckDoesNotWaitForWhatItLeavesRunning(t *testing.T) {
	start := time.Now()
	r := runCheck("sleep 60 & echo done", t.TempDir(), 30*time.Second)
	if r.ExitCode != 0 || r.Output != "done\n" {
		t.Errorf("got %+v", r)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestRunCheckIsBrokenWhenItCannotRunOrIsKilled(t *testing.T) {
	if r := runCheck("true", t.TempDir()+"/gone", time.Minute); r.ExitCode != exitNoStart || r.Error == "" {
		t.Errorf("missing cwd: %+v", r)
	}
	if r := runCheck("kill -9 $$", t.TempDir(), time.Minute); r.ExitCode != 137 {
		t.Errorf("killed: %+v", r)
	}
}

func TestClippedKeepsTheStartAndTheEnd(t *testing.T) {
	c := &clipped{limit: 10}
	c.Write([]byte("0123456789"))
	if got := c.String(); got != "0123456789" {
		t.Errorf("at the limit: %q", got)
	}
	for range 100 {
		c.Write([]byte("abcdefg"))
	}
	if got := c.String(); got != "01234\n[... 700 bytes left out ...]\ncdefg" {
		t.Errorf("over it: %q", got)
	}
	c = &clipped{limit: 100}
	c.Write([]byte("a\xffb\x00c"))
	if got := c.String(); got != "a�bc" {
		t.Errorf("not text: %q", got)
	}
}

func TestACheckThatNeverRanItsLastTimeIsOverdue(t *testing.T) {
	at := func(ago time.Duration) payload {
		return payload{Check: "false", Deadline: time.Now().Add(-ago).Format(time.RFC3339)}
	}
	notYet := &checkResult{ExitCode: 1}
	for _, c := range []struct {
		name string
		p    payload
		pr   progress
		want string
	}{
		{"before the deadline", at(-time.Hour), progress{LastCheck: notYet}, "pending"},
		{"the last check may be running or late", at(8 * time.Minute), progress{LastCheck: notYet}, "pending"},
		{"long past", at(11 * time.Minute), progress{LastCheck: notYet}, "overdue"},
		{"long past, last seen broken", at(11 * time.Minute), progress{LastCheck: &checkResult{ExitCode: 3}}, "overdue"},
		{"add was killed before the timer", at(11 * time.Minute), progress{Fresh: true, LastCheck: notYet}, "overdue"},
		{"nothing recorded", at(11 * time.Minute), progress{}, "overdue"},
		{"expired", at(time.Hour), progress{Outcome: outcomeExpired, LastCheck: notYet}, "expired"},
		{"not sent yet", at(time.Hour), progress{Outcome: outcomePassed, LastCheck: &checkResult{}}, "undelivered"},
	} {
		if got := state(c.p, c.pr); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
