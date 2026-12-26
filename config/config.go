package config

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hark/events"
	"hark/prompt"
	"hark/runner/bash"
	"hark/runner/protocol"
	"hark/settings"
)

const SystemPromptName = "system-prompt.md"

const (
	// Large results fill contexts and cost money. Errors show at the end, so a cut keeps both ends.
	DefaultMaxOutput = 30 << 10
	DefaultTextFlush = 150 * time.Millisecond
)

type Config struct {
	Server        Server
	Middleware    []protocol.Middleware
	MaxOutput     int64
	ContextFiles  []string
	ContextSkills []string
	TextFlush     time.Duration
	Claude        Claude
}

// Server is the [server] section. An empty field isn't set in the file.
type Server struct {
	Listen    string
	Model     string
	Effort    string
	Socket    string
	DB        string
	ExtraPath []settings.Dir
}

// Claude is the [claude] section. An empty Path means the default, "claude" on PATH.
type Claude struct {
	Path        string
	Env         []string
	IdleTimeout time.Duration
	ConfigDir   string
}

func Default() Config {
	return Config{MaxOutput: DefaultMaxOutput, ContextFiles: prompt.DefaultFiles, ContextSkills: prompt.DefaultSkills, TextFlush: DefaultTextFlush, Claude: Claude{IdleTimeout: 5 * time.Minute}}
}

// file has each table as it is written.
type file struct {
	Server struct {
		Listen    string         `toml:"listen"`
		Model     string         `toml:"model"`
		Effort    string         `toml:"effort"`
		Socket    string         `toml:"socket"`
		DB        string         `toml:"db"`
		ExtraPath []settings.Dir `toml:"extra-path"`
	}
	Bash struct {
		Middleware []any  `toml:"middleware"`
		MaxOutput  string `toml:"max-output"`
	}
	Context struct {
		Files  []string `toml:"files"`
		Skills []string `toml:"skills"`
	}
	Stream struct {
		TextFlush string `toml:"text-flush"`
	}
	Claude struct {
		Path string `toml:"path"`
		// Env is any, as toml takes what is no table for an empty map[string]string.
		Env         any    `toml:"env"`
		IdleTimeout string `toml:"idle-timeout"`
		ConfigDir   string `toml:"config-dir"`
	}
}

func Load(path string, explicit bool) (Config, error) {
	cfg := Default()
	set, err := settings.Read(path, explicit)
	if err != nil {
		return Config{}, err
	}
	var raw file
	for _, err := range []error{
		set.Table("server", &raw.Server),
		set.Table("bash", &raw.Bash, "middleware"),
		set.Table("context", &raw.Context),
		set.Table("stream", &raw.Stream),
		set.Table("claude", &raw.Claude, "env"),
	} {
		if err != nil {
			return Config{}, err
		}
	}
	if cfg.Server, err = loadServer(raw, set); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	for i, value := range raw.Bash.Middleware {
		entry, err := parseEntry(value)
		if err != nil {
			return Config{}, fmt.Errorf("%s: bash.middleware[%d]: %w", path, i, err)
		}
		cfg.Middleware = append(cfg.Middleware, entry)
	}
	if raw.Bash.MaxOutput != "" {
		if cfg.MaxOutput, err = bash.ParseSize(raw.Bash.MaxOutput); err != nil {
			return Config{}, fmt.Errorf("%s: bash.max-output: %w", path, err)
		}
	}
	if set.Has("context", "files") {
		cfg.ContextFiles = raw.Context.Files
	}
	if set.Has("context", "skills") {
		cfg.ContextSkills = raw.Context.Skills
	}
	if set.Has("stream", "text-flush") {
		if cfg.TextFlush, err = parseDuration(raw.Stream.TextFlush); err != nil {
			return Config{}, fmt.Errorf("%s: stream.text-flush: %w", path, err)
		}
	}
	if err := loadClaude(&cfg.Claude, raw, set); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func loadServer(raw file, set *settings.Tables) (Server, error) {
	s := Server(raw.Server)
	if s.Listen != "" {
		if _, _, err := net.SplitHostPort(s.Listen); err != nil {
			return Server{}, fmt.Errorf("server.listen: %q is not host:port", s.Listen)
		}
	}
	if set.Has("server", "model") {
		if _, err := events.ParseModelName(s.Model); err != nil {
			return Server{}, fmt.Errorf("server.model: %w", err)
		}
	}
	if set.Has("server", "effort") {
		if _, err := events.ParseEffort(s.Effort); err != nil {
			return Server{}, fmt.Errorf("server.effort: %w", err)
		}
	}
	if set.Has("server", "socket") && !filepath.IsAbs(s.Socket) {
		return Server{}, fmt.Errorf("server.socket: %q is not an absolute path", s.Socket)
	}
	if set.Has("server", "db") && !filepath.IsAbs(s.DB) {
		return Server{}, fmt.Errorf("server.db: %q is not an absolute path", s.DB)
	}
	return s, nil
}

// loadClaude never names a value: the table may hold secrets, and one may be in the wrong place.
func loadClaude(c *Claude, raw file, set *settings.Tables) error {
	if set.Has("claude", "path") {
		if strings.TrimSpace(raw.Claude.Path) == "" {
			return errors.New("claude.path is blank")
		}
		c.Path = raw.Claude.Path
	}
	env, ok := raw.Claude.Env.(map[string]any)
	if set.Has("claude", "env") && !ok {
		return errors.New("claude.env is not a table")
	}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if name == "" || strings.Contains(name, "=") {
			return errors.New(`claude.env: a variable's name is empty or has a "=" in it`)
		}
		value, ok := env[name].(string)
		if !ok {
			return fmt.Errorf("claude.env.%s is not a string", name)
		}
		c.Env = append(c.Env, name+"="+value)
	}
	if set.Has("claude", "config-dir") {
		if !filepath.IsAbs(raw.Claude.ConfigDir) {
			return errors.New("claude.config-dir is not an absolute path")
		}
		c.ConfigDir = raw.Claude.ConfigDir
	}
	if set.Has("claude", "idle-timeout") {
		d, err := parseDuration(raw.Claude.IdleTimeout)
		if err != nil || d == 0 {
			return errors.New("claude.idle-timeout: want a positive Go duration such as 5m")
		}
		c.IdleTimeout = d
	}
	return nil
}

func parseEntry(value any) (protocol.Middleware, error) {
	switch v := value.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return protocol.Middleware{}, errors.New("the program is blank")
		}
		return protocol.Middleware{Program: v}, nil
	case map[string]any:
		sh, ok := v["sh"].(string)
		if len(v) != 1 || !ok || strings.TrimSpace(sh) == "" {
			return protocol.Middleware{}, errors.New(`want a program name or { sh = '...' }`)
		}
		return protocol.Middleware{Sh: sh}, nil
	}
	return protocol.Middleware{}, errors.New(`want a program name or { sh = '...' }`)
}

func parseDuration(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid duration %q: want a Go duration such as 150ms", raw)
	}
	return d, nil
}
