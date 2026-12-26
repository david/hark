package claude

import (
	"fmt"
	"log/slog"
	"os"
	"slices"

	"hark/runner"
	"hark/runner/protocol"
)

const program = "hark-claude"

const help = `hark claude: run sessions on Claude Code. Only the hark server starts it, one for each session.

Usage: hark-claude runner

The server starts it for a session on the claude-code runtime and gives it all
it needs on stdin. It runs the session's claude and commands, tells the server
of all they do, and ends once the session has been idle for a while. It has to
be next to hark, in the same version.

It takes its settings from the [claude] table of the server's hark.toml, all
optional, and reads them each time it starts claude:

  [claude]
  path = "claude"                       # the claude to run, by default the one on PATH
  config-dir = "/abs/dir"               # CLAUDE_CONFIG_DIR for it
  env = { SOME_VARIABLE = "value" }     # variables added to its environment

So a change needs no restart: it applies to each session from its next turn
that starts a claude, which is once the session was idle for [server]
idle-timeout. A mistake in the table fails the turns, with an error that names
the setting but never its value. So does a hark.toml that is gone since the
server started. One that is created while the server runs counts once the server
is restarted.
`

// Main is the program hark-claude. How claude is launched is as in defaults where hark.toml doesn't say.
func Main(defaults Config) {
	args := os.Args[1:]
	switch {
	case slices.ContainsFunc(args, func(arg string) bool { return arg == "-h" || arg == "-help" || arg == "--help" }):
		fmt.Print(help)
	case slices.Equal(args, []string{protocol.Command}):
		open := func(start protocol.Start, log *slog.Logger) (runner.Runtime, error) {
			return open(start, defaults, log)
		}
		if err := runner.Main(program, open, os.Stdin, os.Stderr); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "error: want one argument, %s\n\n%s", protocol.Command, help)
		os.Exit(2)
	}
}

func open(start protocol.Start, cfg Config, log *slog.Logger) (runner.Runtime, error) {
	if start.Runtime != RuntimeName {
		return nil, fmt.Errorf("%s has no runtime %s", program, start.Runtime)
	}
	cfg.MaxOutput, cfg.Log = start.MaxOutput, log
	r := New(cfg)
	r.load = func() (Config, error) { return Load(start.ConfigFile, cfg) }
	return r, nil
}
