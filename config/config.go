package config

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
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
	DefaultTextFlush = 150 * time.Millisecond
)

type Config struct {
	// Found is whether there is a hark.toml. Without one, all else is the defaults.
	Found         bool
	Server        Server
	Middleware    []protocol.Middleware
	MaxOutput     int64
	ContextFiles  []string
	ContextSkills []string
	TextFlush     time.Duration
}

// Server is the [server] section. An empty field isn't set in the file.
type Server struct {
	Listen    string
	Model     string
	Effort    string
	Socket    string
	DB        string
	ExtraPath []settings.Dir
	// IdleTimeout is how long a session's process waits for its next turn.
	IdleTimeout time.Duration
}

func Default() Config {
	return Config{MaxOutput: bash.DefaultMaxOutput, ContextFiles: prompt.DefaultFiles, ContextSkills: prompt.DefaultSkills, TextFlush: DefaultTextFlush, Server: Server{IdleTimeout: 5 * time.Minute}}
}

// file has each table as it is written.
type file struct {
	Server struct {
		Listen      string         `toml:"listen"`
		Model       string         `toml:"model"`
		Effort      string         `toml:"effort"`
		Socket      string         `toml:"socket"`
		DB          string         `toml:"db"`
		ExtraPath   []settings.Dir `toml:"extra-path"`
		IdleTimeout string         `toml:"idle-timeout"`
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
}

func Load(path string, explicit bool) (Config, error) {
	cfg := Default()
	set, err := settings.Read(path, explicit)
	if err != nil {
		return Config{}, err
	}
	cfg.Found = set.Found
	var raw file
	for _, err := range []error{
		set.Table("server", &raw.Server),
		set.Table("bash", &raw.Bash, "middleware"),
		set.Table("context", &raw.Context),
		set.Table("stream", &raw.Stream),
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
	return cfg, nil
}

func loadServer(raw file, set *settings.Tables) (Server, error) {
	r := raw.Server
	s := Server{Listen: r.Listen, Model: r.Model, Effort: r.Effort, Socket: r.Socket, DB: r.DB, ExtraPath: r.ExtraPath, IdleTimeout: Default().Server.IdleTimeout}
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
	if set.Has("server", "idle-timeout") {
		d, err := parseDuration(r.IdleTimeout)
		if err != nil || d == 0 {
			return Server{}, fmt.Errorf("server.idle-timeout: %q is not a positive Go duration such as 5m", r.IdleTimeout)
		}
		s.IdleTimeout = d
	}
	return s, nil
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
