package claudecode

import (
	"context"
	"encoding/json/jsontext"
	"log/slog"
	"time"

	"hark/config"
	"hark/runner/protocol"
	"hark/runtimes"
)

const (
	toolName = "mcp__hark__bash"
)

// Config is how to launch claude. Its JSON is what a server gives the process that does so.
type Config struct {
	Path      string   `json:"path"`
	Env       []string `json:"env"`
	BaseEnv   []string `json:"-"`
	ConfigDir string   `json:"configDir"`
	// MaxOutput is hark's bash output limit; claude's own limits are set above the largest result it allows.
	MaxOutput int64        `json:"maxOutput"`
	Log       *slog.Logger `json:"-"`

	StartTimeout   time.Duration `json:"startTimeout"`
	InterruptGrace time.Duration `json:"interruptGrace"`

	// Tee is a file that gets a copy of every line claude writes, for recording fixtures; it is not a hark.toml setting.
	Tee string `json:"tee"`
}

type Runtime struct {
	cfg  Config
	tool jsontext.Value
}

// FromSettings is how hark.toml has claude launched, the same for the server's turns and for a program's Copy.
func FromSettings(settings config.Config) Config {
	c := settings.Claude
	return Config{Path: c.Path, Env: c.Env, ConfigDir: c.ConfigDir, MaxOutput: settings.MaxOutput}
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
		cfg.MaxOutput = config.DefaultMaxOutput
	}
	return &Runtime{cfg: cfg, tool: tool(cfg.resultLimit())}
}

// resultLimit is the largest JSON result hark's limit allows: two streams of MaxOutput bytes, each byte at most six escaped.
func (c Config) resultLimit() int64 {
	return 12*c.MaxOutput + 1<<20
}

func (r *Runtime) Open(_ context.Context, spec protocol.Session, host runtimes.Host) (runtimes.Session, error) {
	s := &session{rt: r, spec: spec, host: host}
	if id := spec.Resume.RuntimeSessionID; id != "none" {
		s.claudeID = id
	}
	return s, nil
}
