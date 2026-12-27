package main

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/claude/claudetest"
	"hark/claude/compact"
	"hark/client/clienttest"
	"hark/harktest/servertest"
)

// The in-test server runs hark mw exec for every bash call.
func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": servertest.HarkExec, "claude": claudetest.Main, "hark-claude": claudetest.HarkClaude, "hark-claude-compact": compact.Main, "hark-tui": harkTUI})
}

func harkTUI() {
	grace, err := time.ParseDuration(os.Getenv("TEST_QUIT_GRACE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: TEST_QUIT_GRACE: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], processEnvironment(grace)))
}
