package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"hark/events"
	"hark/executor"
	"hark/prompt"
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

type file struct {
	Server struct {
		Listen    string         `toml:"listen"`
		Model     string         `toml:"model"`
		Effort    string         `toml:"effort"`
		Socket    string         `toml:"socket"`
		DB        string         `toml:"db"`
		ExtraPath []settings.Dir `toml:"extra-path"`
	} `toml:"server"`
	Bash struct {
		Middleware []any  `toml:"middleware"`
		MaxOutput  string `toml:"max-output"`
	} `toml:"bash"`
	Context struct {
		Files  []string `toml:"files"`
		Skills []string `toml:"skills"`
	} `toml:"context"`
	Stream struct {
		TextFlush string `toml:"text-flush"`
	} `toml:"stream"`
	Claude struct {
		Path        string            `toml:"path"`
		Env         map[string]string `toml:"env"`
		IdleTimeout string            `toml:"idle-timeout"`
		ConfigDir   string            `toml:"config-dir"`
	} `toml:"claude"`
}

func Load(path string, explicit bool) (Config, error) {
	cfg := Default()
	var raw file
	meta, err := toml.DecodeFile(path, &raw)
	switch {
	case errors.Is(err, fs.ErrNotExist) && !explicit:
		return cfg, nil
	case err != nil:
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := settings.CheckTables(meta); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	var unknown []string
	for _, key := range meta.Undecoded() {
		// Middleware entries decode as any; parseEntry checks their keys.
		if strings.HasPrefix(key.String(), "bash.middleware.") || slices.Contains(settings.PolicyTables, key[0]) {
			continue
		}
		unknown = append(unknown, key.String())
	}
	if len(unknown) > 0 {
		return Config{}, fmt.Errorf("%s: unknown keys %s", path, strings.Join(unknown, ", "))
	}
	if cfg.Server, err = loadServer(raw, meta); err != nil {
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
		if cfg.MaxOutput, err = executor.ParseSize(raw.Bash.MaxOutput); err != nil {
			return Config{}, fmt.Errorf("%s: bash.max-output: %w", path, err)
		}
	}
	if meta.IsDefined("context", "files") {
		cfg.ContextFiles = raw.Context.Files
	}
	if meta.IsDefined("context", "skills") {
		cfg.ContextSkills = raw.Context.Skills
	}
	if meta.IsDefined("stream", "text-flush") {
		if cfg.TextFlush, err = parseDuration(raw.Stream.TextFlush); err != nil {
			return Config{}, fmt.Errorf("%s: stream.text-flush: %w", path, err)
		}
	}
	if err := loadClaude(&cfg.Claude, raw, meta); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func loadServer(raw file, meta toml.MetaData) (Server, error) {
	s := Server(raw.Server)
	if s.Listen != "" {
		if _, _, err := net.SplitHostPort(s.Listen); err != nil {
			return Server{}, fmt.Errorf("server.listen: %q is not host:port", s.Listen)
		}
	}
	if meta.IsDefined("server", "model") {
		if _, err := events.ParseModelName(s.Model); err != nil {
			return Server{}, fmt.Errorf("server.model: %w", err)
		}
	}
	if meta.IsDefined("server", "effort") {
		if _, err := events.ParseEffort(s.Effort); err != nil {
			return Server{}, fmt.Errorf("server.effort: %w", err)
		}
	}
	if meta.IsDefined("server", "socket") && !filepath.IsAbs(s.Socket) {
		return Server{}, fmt.Errorf("server.socket: %q is not an absolute path", s.Socket)
	}
	if meta.IsDefined("server", "db") && !filepath.IsAbs(s.DB) {
		return Server{}, fmt.Errorf("server.db: %q is not an absolute path", s.DB)
	}
	return s, nil
}

func loadClaude(c *Claude, raw file, meta toml.MetaData) error {
	if meta.IsDefined("claude", "path") {
		if strings.TrimSpace(raw.Claude.Path) == "" {
			return errors.New("claude.path is blank")
		}
		c.Path = raw.Claude.Path
	}
	for _, name := range slices.Sorted(maps.Keys(raw.Claude.Env)) {
		if name == "" || strings.Contains(name, "=") {
			return fmt.Errorf("claude.env: invalid variable name %q", name)
		}
		c.Env = append(c.Env, name+"="+raw.Claude.Env[name])
	}
	if meta.IsDefined("claude", "config-dir") {
		if !filepath.IsAbs(raw.Claude.ConfigDir) {
			return fmt.Errorf("claude.config-dir: %q is not an absolute path", raw.Claude.ConfigDir)
		}
		c.ConfigDir = raw.Claude.ConfigDir
	}
	if meta.IsDefined("claude", "idle-timeout") {
		d, err := parseDuration(raw.Claude.IdleTimeout)
		if err != nil || d == 0 {
			return fmt.Errorf("claude.idle-timeout: invalid duration %q: want a positive Go duration such as 5m", raw.Claude.IdleTimeout)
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
