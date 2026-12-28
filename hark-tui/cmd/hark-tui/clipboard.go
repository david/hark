package main

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// OSC 52 reaches the terminal, even over ssh, but not every terminal honours it, so a local clipboard tool backs it up.
func clipboardCommand(getenv func(string) string, lookPath func(string) (string, error)) []string {
	if getenv("WAYLAND_DISPLAY") != "" {
		if path, err := lookPath("wl-copy"); err == nil {
			return []string{path}
		}
	}
	if getenv("DISPLAY") != "" {
		if path, err := lookPath("xclip"); err == nil {
			return []string{path, "-selection", "clipboard"}
		}
	}
	return nil
}

func copier(argv []string) func(string) error {
	if argv == nil {
		return nil
	}
	return func(text string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(text)
		// No output pipes: the tool leaves a process behind to serve the clipboard, and it would hold them open.
		return cmd.Run()
	}
}
