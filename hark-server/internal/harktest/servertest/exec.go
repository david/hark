package servertest

import (
	"flag"
	"fmt"
	"os"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/runtimes/scripted"
)

// HarkExec is a hark-server that only does what a server in a test starts it for: to run a session, and each command. A
// test binary with such a server needs it as its hark-server, in testscript.Main.
func HarkExec() {
	if len(os.Args) == 2 && os.Args[1] == protocol.Command {
		if err := runner.Main("hark-server", scripted.Open, os.Stdin, os.Stderr); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}
	fs := flag.NewFlagSet("hark-server mw exec", flag.ExitOnError)
	maxOutput := fs.Int64("max-output", 0, "")
	spillDir := fs.String("spill-dir", "", "")
	timeout := fs.Duration("timeout", bash.DefaultTimeout, "")
	if len(os.Args) < 3 || os.Args[1] != "mw" || os.Args[2] != "exec" {
		fmt.Fprintln(os.Stderr, "error: this test's hark-server only serves runner and mw exec")
		os.Exit(2)
	}
	fs.Parse(os.Args[3:])
	if err := bash.Serve(os.Stdin, os.Stdout, *maxOutput, *spillDir, *timeout); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
