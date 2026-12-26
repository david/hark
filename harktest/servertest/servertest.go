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
	"hark/server"
)

func Config(dir string, newID func() uuid.UUID, now func() time.Time) server.Config {
	if os.Args[0] == "hark" {
		panic("this test's server started the tests themselves to run a session; its TestMain must have HarkExec as hark")
	}
	claudeCode, _ := events.ParseRuntimeName("claude-code")
	scriptedName, _ := events.ParseRuntimeName("scripted")
	opus, _ := events.ParseModelName("opus")
	scriptedModel, _ := events.ParseModelName("scripted")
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
		DefaultRuntime: claudeCode,
		Runtimes: map[events.RuntimeName]server.Runtime{
			claudeCode:   {Program: "hark-claude", DefaultModel: opus, DefaultEffort: events.DefaultEffort()},
			scriptedName: {DefaultModel: scriptedModel, DefaultEffort: events.DefaultEffort()},
		},
		BasePrompt: base,
		NewID:      newID,
		Now:        now,
		Log:        slog.New(slog.DiscardHandler),
		TextFlush:  config.DefaultTextFlush,
	}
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
