package servertest

import (
	"flag"
	"fmt"
	"os"

	"hark/executor"
)

// HarkExec is a hark that only serves mw exec, which a server in a test runs for each command.
func HarkExec() {
	fs := flag.NewFlagSet("hark mw exec", flag.ExitOnError)
	maxOutput := fs.Int64("max-output", 0, "")
	spillDir := fs.String("spill-dir", "", "")
	if len(os.Args) < 3 || os.Args[1] != "mw" || os.Args[2] != "exec" {
		fmt.Fprintln(os.Stderr, "error: this test's hark only serves mw exec")
		os.Exit(2)
	}
	fs.Parse(os.Args[3:])
	if err := executor.Serve(os.Stdin, os.Stdout, *maxOutput, *spillDir); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
