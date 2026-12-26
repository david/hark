package servertest

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"uuid"

	"hark/client"
	"hark/config"
	"hark/events"
	"hark/prompt"
	"hark/runtimes/claudecode"
	"hark/server"
)

func Config(dir string, newID func() uuid.UUID, now func() time.Time) server.Config {
	if os.Args[0] == "hark" {
		panic("this test's server started the tests themselves to run a session; its TestMain must have HarkExec as hark")
	}
	opus, _ := events.ParseModelName("opus")
	base, _ := events.ParseSystemPrompt("test base prompt")
	hark, _ := exec.LookPath("hark")
	return server.Config{
		Version:        server.Version{Version: "v0.1.0-test", Commit: "0123abc"},
		Home:           filepath.Join(dir, "home"),
		ContextCeiling: dir,
		ContextFiles:   prompt.DefaultFiles,
		ContextSkills:  prompt.DefaultSkills,
		HarkPath:       hark,
		Socket:         filepath.Join(dir, "hark.sock"),
		DB:             filepath.Join(dir, "hark.db"),
		DefaultModel:   opus,
		DefaultEffort:  events.DefaultEffort(),
		Claude:         claudecode.Config{Path: FakeClaude(hark), InterruptGrace: time.Second},
		BasePrompt:     base,
		NewID:          newID,
		Now:            now,
		Log:            slog.New(slog.DiscardHandler),
		TextFlush:      config.DefaultTextFlush,
	}
}

// FakeClaude is the fake claude next to the test's hark, never a PATH lookup, so the default suite can't run the real one.
func FakeClaude(hark string) string {
	if hark == "" {
		return "/nonexistent/claude"
	}
	return filepath.Join(filepath.Dir(hark), "claude")
}

// WaitReady makes a request rather than only dialing: the socket accepts connections before migrations finish.
func WaitReady(socket string, stopped <-chan struct{}) error {
	deadline := time.Now().Add(5 * time.Second)
	http := client.HTTP(socket)
	http.Timeout = 5 * time.Second
	for {
		resp, err := http.Get("http://hark/")
		if err == nil {
			return resp.Body.Close()
		}
		select {
		case <-stopped:
			return errors.New("server stopped")
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return errors.New("no server on " + socket + " after 5s")
		}
	}
}
