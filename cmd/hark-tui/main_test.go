package main

import (
	"flag"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"hark/executor"
	"hark/harktest"
	"hark/harktest/fakeclaude"
)

// The in-test server runs hark mw exec for every bash call.
func TestMain(m *testing.M) {
	harktest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark": harkExec, "claude": fakeclaude.Main, "hark-tui": harkTUI})
}

func harkTUI() {
	grace, err := time.ParseDuration(os.Getenv("TEST_QUIT_GRACE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: TEST_QUIT_GRACE: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], processEnvironment(grace)))
}

func harkExec() {
	fs := flag.NewFlagSet("hark mw exec", flag.ExitOnError)
	maxOutput := fs.Int64("max-output", 0, "")
	spillDir := fs.String("spill-dir", "", "")
	if len(os.Args) < 3 || os.Args[1] != "mw" || os.Args[2] != "exec" {
		fmt.Fprintln(os.Stderr, "error: this test's hark only serves mw exec")
		os.Exit(2)
	}
	fs.Parse(os.Args[3:])
	if err := executor.Serve(os.Stdin, os.Stdout, *maxOutput, *spillDir); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
