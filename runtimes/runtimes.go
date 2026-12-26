// Package runtimes has the runtimes of hark's own runner.
package runtimes

import (
	"errors"
	"fmt"
	"log/slog"

	"hark/claude"
	"hark/runner"
	"hark/runner/protocol"
	"hark/runtimes/scripted"
)

func Open(start protocol.Start, log *slog.Logger) (runner.Runtime, error) {
	switch start.Runtime {
	case "claude-code":
		var cfg claude.Config
		if err := protocol.Decode(start.Settings, &cfg); err != nil {
			return nil, fmt.Errorf("the claude-code runtime's settings can't be read%s", runner.Where(err))
		}
		cfg.Log = log
		return claude.New(cfg), nil
	case "scripted":
		return scripted.Runtime{}, nil
	}
	return nil, errors.New("hark has no runtime " + start.Runtime)
}
