package claude

import (
	"context"
	"encoding/json/jsontext"
	"log/slog"
	"time"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-runner/protocol"
)

const (
	// RuntimeName is the name of the runtime, as sessions have it.
	RuntimeName = "claude-code"
	toolName    = "mcp__hark__bash"
)

// Config is how to launch claude.
type Config struct {
	Path      string
	Env       []string
	BaseEnv   []string
	ConfigDir string
	// MaxOutput is hark's bash output limit; claude's own limits are set above the largest result it allows.
	MaxOutput int64
	Log       *slog.Logger

	StartTimeout   time.Duration
	InterruptGrace time.Duration

	// Tee is a file that gets a copy of every line claude writes, for recording fixtures; it is not a setting.
	Tee string
}

type Runtime struct {
	cfg  Config
	tool jsontext.Value
	// load, when set, has the settings to launch claude with. They are read each time: a turn may have failed for a
	// mistake in them, and the session's next one is to work once that is fixed.
	load func() (Config, error)
}

// launcher is the runtime with the settings as they are now.
func (r *Runtime) launcher() (*Runtime, error) {
	if r.load == nil {
		return r, nil
	}
	cfg, err := r.load()
	if err != nil {
		return nil, err
	}
	return New(cfg), nil
}

func New(cfg Config) *Runtime {
	if cfg.Path == "" {
		cfg.Path = "claude"
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.StartTimeout == 0 {
		cfg.StartTimeout = 60 * time.Second
	}
	if cfg.InterruptGrace == 0 {
		cfg.InterruptGrace = 10 * time.Second
	}
	if cfg.MaxOutput == 0 {
		cfg.MaxOutput = bash.DefaultMaxOutput
	}
	return &Runtime{cfg: cfg, tool: tool(cfg.resultLimit())}
}

// resultLimit is the largest JSON result hark's limit allows: two streams of MaxOutput bytes, each byte at most six escaped.
func (c Config) resultLimit() int64 {
	return 12*c.MaxOutput + 1<<20
}

func (r *Runtime) Open(_ context.Context, spec protocol.Session, host runner.Host) (runner.Session, error) {
	s := &session{rt: r, spec: spec, host: host}
	if id := spec.Resume.RuntimeSessionID; id != "none" {
		s.claudeID = id
	}
	return s, nil
}
