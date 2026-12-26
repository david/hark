package main

import (
	"flag"
	"io"
	"os"

	"hark/runner"
	"hark/runner/protocol"
	"hark/runtimes"
)

var runnerCommand = command{
	name:    protocol.Command,
	summary: "Run one session's runtime and commands. Only the server starts it.",
	about:   "Run one session's runtime and commands for the server that started it, which gives it all it needs on stdin.",
	run: func(fs *flag.FlagSet, args []string, _ io.Writer) error {
		if _, err := parse(fs, args, 0); err != nil {
			return err
		}
		return runner.Main("hark", runtimes.Open, os.Stdin, os.Stderr)
	},
	hidden: true,
}
