package claude_test

import (
	"os"
	"testing"

	"github.com/david/hark/hark-claude/internal/claude/claudetest"
)

func TestMain(m *testing.M) {
	// Built with -race, a program sleeps a second as it exits, and these tests run themselves as claude.
	if _, set := os.LookupEnv("GORACE"); !set {
		os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
	if os.Getenv("CLAUDECODE_TEST_FAKE") != "" {
		claudetest.Main()
	}
	os.Exit(m.Run())
}
