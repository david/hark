package main

import (
	"strings"
	"testing"
)

func TestEveryCommandIsInAGroupWithASummary(t *testing.T) {
	for _, cmd := range commands {
		if _, ok := findGroup(strings.Fields(cmd.name)[0]); !ok && !cmd.hidden {
			t.Errorf("hark %s is in no group", cmd.name)
		}
		if cmd.summary == "" || strings.Contains(cmd.summary, "\n") {
			t.Errorf("hark %s needs a one-line summary, got %q", cmd.name, cmd.summary)
		}
	}
	for _, g := range groups {
		if len(groupCommands(g.name)) == 0 {
			t.Errorf("group %s has no commands", g.name)
		}
	}
}

func TestTopLevelHelpFitsOnAScreen(t *testing.T) {
	t.Setenv("PATH", "")
	if lines := strings.Count(usage(), "\n"); lines > 30 {
		t.Errorf("hark --help has %d lines, want at most 30", lines)
	}
}
