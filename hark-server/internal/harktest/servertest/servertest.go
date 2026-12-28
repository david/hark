package servertest

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"uuid"

	"github.com/david/hark/hark-server/internal/config"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/prompt"
	"github.com/david/hark/hark-server/internal/server"
)

func Config(dir string, newID func() uuid.UUID, now func() time.Time) server.Config {
	if os.Args[0] == "hark-server" {
		panic("this test's server started the tests themselves to run a session; its TestMain must have HarkExec as hark-server")
	}
	claudeCode, _ := events.ParseRuntimeName("claude-code")
	scriptedName, _ := events.ParseRuntimeName("scripted")
	opus, _ := events.ParseModelName("opus")
	scriptedModel, _ := events.ParseModelName("scripted")
	base, _ := events.ParseSystemPrompt("test base prompt")
	hark, _ := exec.LookPath("hark-server")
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
