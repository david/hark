package claudetest

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"hark/claude"
)

// LinesVariable names a file that gets a copy of all that claude writes, for recording fixtures.
const LinesVariable = "HARK_TEST_CLAUDE_LINES"

// HarkClaude is a hark-claude for tests, which never runs a claude that is only on PATH, as that may be the real one.
func HarkClaude() {
	cfg := claude.Config{Path: fakeOnPath(), InterruptGrace: time.Second}
	if lines := os.Getenv(LinesVariable); lines != "" {
		cfg.Tee, cfg.InterruptGrace = lines, 0
	}
	claude.Main(cfg)
}

// fakeOnPath is the fake claude in this program's directory, or one that a test put before that directory on PATH.
func fakeOnPath() string {
	own := filepath.Dir(os.Args[0])
	path := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range path[:max(0, slices.Index(path, own))] {
		path := filepath.Join(dir, "claude")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return filepath.Join(own, "claude")
}
