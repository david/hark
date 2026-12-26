package claude

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hark/settings"
)

const (
	table = "claude"
	// saving is how long a file that is being saved may be missing or empty.
	saving = 100 * time.Millisecond
)

// tableKeys are the [claude] table as it is written.
type tableKeys struct {
	Path string `toml:"path"`
	// Env is any, as toml takes what is no table for an empty map[string]string.
	Env       any    `toml:"env"`
	ConfigDir string `toml:"config-dir"`
}

// Load is how the hark.toml at path has claude launched, the same for a turn as for a program's Copy: any difference could
// miss the prompt cache. What it doesn't say is as in cfg, and all of it when path is empty, as the server had no file.
// Its errors name the setting and never a value: the table may hold secrets, one may be in the wrong place, and a turn's
// error is recorded.
func Load(path string, cfg Config) (Config, error) {
	file, err := read(path)
	if err != nil {
		return Config{}, err
	}
	if file.Has(table, "idle-timeout") {
		return Config{}, fmt.Errorf("%s: claude.idle-timeout is now a setting of the server: move it to the [server] table", path)
	}
	var keys tableKeys
	if err := file.Table(table, &keys, "env"); err != nil {
		return Config{}, err
	}
	if err := cfg.take(file, keys); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.Path == "" {
		cfg.Path = "claude"
	}
	// One that isn't found is left for the error of its launch.
	if found, err := exec.LookPath(cfg.Path); err == nil {
		cfg.Path = found
	}
	return cfg, nil
}

// read refuses to go on without a file that the server had: on the defaults, claude could run on another account, and
// wouldn't find the session's conversation.
func read(path string) (*settings.Tables, error) {
	if path == "" {
		return settings.Read(path, false)
	}
	file, err := settings.Read(path, true)
	if errors.Is(err, fs.ErrNotExist) || err == nil && file.Empty() {
		time.Sleep(saving)
		file, err = settings.Read(path, true)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s is missing, and the hark server had read it when it started: put it back", path)
	}
	return file, err
}

func (c *Config) take(file *settings.Tables, keys tableKeys) error {
	if file.Has(table, "path") {
		if strings.TrimSpace(keys.Path) == "" {
			return errors.New("claude.path is blank")
		}
		c.Path = keys.Path
	}
	if file.Has(table, "env") {
		env, ok := keys.Env.(map[string]any)
		if !ok {
			return errors.New("claude.env is not a table")
		}
		for _, name := range slices.Sorted(maps.Keys(env)) {
			if name == "" || strings.ContainsAny(name, "=\x00") {
				return errors.New(`claude.env: a variable's name is empty or has a "=" or a NUL in it`)
			}
			value, ok := env[name].(string)
			if !ok || strings.Contains(value, "\x00") {
				return fmt.Errorf("claude.env.%s is not a string without NUL", name)
			}
			c.Env = append(c.Env, name+"="+value)
		}
	}
	if file.Has(table, "config-dir") {
		if !filepath.IsAbs(keys.ConfigDir) {
			return errors.New("claude.config-dir is not an absolute path")
		}
		c.ConfigDir = keys.ConfigDir
	}
	return nil
}
