package main

import (
	"flag"
	"io"
	"os"

	"hark/runner/process"
)

var runnerCommand = command{
	name:    process.Command,
	summary: "Run one session's runtime and commands. Only the server starts it.",
	about:   "Run one session's runtime and commands for the server that started it, which gives it all it needs on stdin.",
	run: func(fs *flag.FlagSet, args []string, _ io.Writer) error {
		if _, err := parse(fs, args, 0); err != nil {
			return err
		}
		return process.Main(os.Stdin, os.Stderr)
	},
	hidden: true,
}
