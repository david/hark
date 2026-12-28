package main

import (
	"flag"
	"io"
	"os"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/runtimes/scripted"
)

var runnerCommand = command{
	name:    protocol.Command,
	summary: "Run one scripted session's runtime and commands. Only the server starts it.",
	about:   "Run one scripted session's runtime and commands for the server that started it, which gives it all it needs on stdin.",
	run: func(fs *flag.FlagSet, args []string, _ io.Writer) error {
		if _, err := parse(fs, args, 0); err != nil {
			return err
		}
		// The server starts it as /proc/self/exe, and it would be listed as "exe".
		os.WriteFile("/proc/self/comm", []byte("hark-runner"), 0)
		return runner.Main("hark-server", scripted.Open, os.Stdin, os.Stderr)
	},
	hidden: true,
}
