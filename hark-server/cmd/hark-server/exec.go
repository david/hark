package main

import (
	"flag"
	"io"
	"os"

	"github.com/david/hark/hark-runner/bash"
)

var mwExecCommand = command{
	name:    "mw exec",
	args:    "[--max-output SIZE] [--spill-dir DIR] [--timeout DURATION] < request.json",
	summary: `→ {"exitCode","stdout","stderr"}. Run a bash request: the innermost step of every chain. The server runs it; agents rarely do.`,
	about:   `Run a bash request and print the response: the innermost middleware. It reads {"command","description","env","stdin","session"} (only command is required), runs "bash -c command" with env added to its environment and stdin as its input, and prints {"exitCode","stdout","stderr"}, exiting 0 even when the command fails. With --max-output, a stream longer than SIZE keeps its first and last halves of SIZE, with a line "[truncated: CUT cut of TOTAL total, full output at FILE. Narrow the command or read only the part you need from the file.]" between them; FILE, in --spill-dir, holds the whole stream. Without a saved FILE the line names none. Each stream has its own SIZE. SIZE is N, NKiB, NMiB or NGiB. Invalid UTF-8 becomes U+FFFD; a command killed by a signal exits 128+signal. A command that is still running after --timeout, a Go duration such as 45m, is stopped with everything it started, also in the background or with setsid: SIGTERM, then SIGKILL after 2 seconds. The response then has the output so far, exitCode 124, and a line at the end of stderr that says so, and whether some processes, such as those of sudo, could not be stopped. What a command that ends in time leaves in the background goes on.`,
	run:     mwExec,
}

func mwExec(fs *flag.FlagSet, args []string, out io.Writer) error {
	maxOutput := fs.String("max-output", "", "cut each output stream to this size, keeping its start and end (default: no limit)")
	spillDir := fs.String("spill-dir", "", "the directory for the full output of a cut stream")
	timeout := fs.Duration("timeout", bash.DefaultTimeout, "stop a command that runs for this long; 0s is no limit")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	var limit int64
	if *maxOutput != "" {
		var err error
		if limit, err = bash.ParseSize(*maxOutput); err != nil {
			return err
		}
	}
	return bash.Serve(os.Stdin, out, limit, *spillDir, *timeout)
}
