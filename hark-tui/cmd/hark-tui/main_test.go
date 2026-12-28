package main

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/david/hark/hark-client/clienttest"
)

func TestMain(m *testing.M) {
	clienttest.NoRaceExitSleep()
	testscript.Main(m, map[string]func(){"hark-tui": harkTUI})
}

func harkTUI() {
	grace, err := time.ParseDuration(os.Getenv("TEST_QUIT_GRACE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: TEST_QUIT_GRACE: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], processEnvironment(grace)))
}
