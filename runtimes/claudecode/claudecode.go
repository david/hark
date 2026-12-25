package claudecode

import (
	"context"
	"encoding/json/jsontext"
	"io"
	"log/slog"
	"time"
	"uuid"

	"hark/config"
	"hark/runtimes"
)

const (
	toolName = "mcp__hark__bash"
)

type Config struct {
	Path      string
	Env       []string
	BaseEnv   []string
	ConfigDir string
	NewID     func() uuid.UUID
	// MaxOutput is hark's bash output limit; claude's own limits are set above the largest result it allows.
	MaxOutput int64
	Log       *slog.Logger

	StartTimeout   time.Duration
	InterruptGrace time.Duration
	IdleTimeout    time.Duration
	CompactTimeout time.Duration

	Raw RawLog

	// Tee gets a copy of every line claude writes, for recording fixtures; it is not a hark.toml setting.
	Tee io.Writer
}

type RawLog interface {
	Record(sessionID, turnID, direction string, data []byte)
}

type Runtime struct {
	cfg  Config
	tool jsontext.Value
}

// FromSettings is how hark.toml has claude launched, the same for the server's turns and for a program's Copy.
func FromSettings(settings config.Config) Config {
	c := settings.Claude
	return Config{Path: c.Path, Env: c.Env, IdleTimeout: c.IdleTimeout, ConfigDir: c.ConfigDir, MaxOutput: settings.MaxOutput}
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
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 5 * time.Minute
	}
	if cfg.CompactTimeout == 0 {
		cfg.CompactTimeout = 15 * time.Minute
	}
	if cfg.InterruptGrace == 0 {
		cfg.InterruptGrace = 10 * time.Second
	}
	if cfg.NewID == nil {
		cfg.NewID = uuid.NewV4
	}
	if cfg.MaxOutput == 0 {
		cfg.MaxOutput = config.DefaultMaxOutput
	}
	return &Runtime{cfg: cfg, tool: tool(cfg.resultLimit())}
}

// resultLimit is the largest JSON result hark's limit allows: two streams of MaxOutput bytes, each byte at most six escaped.
func (c Config) resultLimit() int64 {
	return 12*c.MaxOutput + 1<<20
}

func (r *Runtime) Open(_ context.Context, spec runtimes.SessionSpec, tools runtimes.Tools) (runtimes.Session, error) {
	s := &session{rt: r, spec: spec, tools: tools}
	if id := spec.Resume.RuntimeSessionID; id != "none" {
		s.claudeID = id
	}
	return s, nil
}
