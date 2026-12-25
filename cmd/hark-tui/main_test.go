package main

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/claudecompact"
	"hark/harktest"
	"hark/harktest/fakeclaude"
	"hark/harktest/servertest"
)

// The in-test server runs hark mw exec for every bash call.
func TestMain(m *testing.M) {
	harktest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": servertest.HarkExec, "claude": fakeclaude.Main, "hark-claude-compact": claudecompact.Main, "hark-tui": harkTUI})
}

func harkTUI() {
	grace, err := time.ParseDuration(os.Getenv("TEST_QUIT_GRACE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: TEST_QUIT_GRACE: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], processEnvironment(grace)))
}
