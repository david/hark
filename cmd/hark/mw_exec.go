package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// A turn that began before hark-server was a program of its own runs its commands with hark mw exec, also after the
// update. It hands over to the hark-server next to it, never to one on PATH, which may be of another installation. Once
// no such turn is left, this file and its test can go.
func init() {
	if len(os.Args) < 3 || !slices.Equal(os.Args[1:3], []string{"mw", "exec"}) {
		return
	}
	hark, err := os.Executable()
	if err == nil {
		server := filepath.Join(filepath.Dir(hark), "hark-server")
		err = fmt.Errorf("%s: %w: run hark's installer again", server, syscall.Exec(server, append([]string{server}, os.Args[1:]...), os.Environ()))
	}
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}
