package claudetest

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/david/hark/hark-claude/internal/claude"
	"github.com/david/hark/hark-runner/protocol"
)

// LinesVariable names a file that gets a copy of all that claude writes, for recording fixtures.
const LinesVariable = "HARK_TEST_CLAUDE_LINES"

// HarkClaude is a hark-claude for tests, which never runs a claude that is only on PATH, as that may be the real one. It
// takes the server's version of the protocol from the file $WORK/server-protocol, if there is one, as if it were of
// another version than the server.
func HarkClaude() {
	if version, err := os.ReadFile(filepath.Join(os.Getenv("WORK"), "server-protocol")); err == nil && slices.Equal(os.Args[1:], []string{protocol.Command}) {
		start, err := io.ReadAll(os.Stdin)
		if err != nil {
			panic(err)
		}
		r, w, err := os.Pipe()
		if err != nil {
			panic(err)
		}
		os.Stdin = r
		go func() {
			w.Write(bytes.Replace(start, []byte(fmt.Sprintf(`"protocol":%d`, protocol.Version)), []byte(`"protocol":`+strings.TrimSpace(string(version))), 1))
			w.Close()
		}()
	}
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
