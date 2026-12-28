// The program claude is the fake one. As claude fixture NAME it prints a fixture, for the tests of other projects.
package main

import (
	"fmt"
	"os"

	"github.com/david/hark/hark-claude/internal/claude/claudetest"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "fixture" {
		data, err := claudetest.Fixture(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		os.Stdout.Write(data)
		return
	}
	claudetest.Main()
}
