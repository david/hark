package claude

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	// FileName is that of the settings, in the server's directory of settings.
	FileName = "claude.toml"
	// saving is how long a file that is being saved may be missing or empty.
	saving = 100 * time.Millisecond
)

// Place is where a server has its settings, as it tells runners and runs. This program never looks for them itself: one
// that a server on trial started would find the user's, and run on their account.
type Place struct {
	Dir string
	// Seen has the names of the files that the server has seen in Dir.
	Seen []string
}

type fileKeys struct {
	Path string `toml:"path"`
	// Env is any, as toml takes what is no table for an empty map[string]string.
	Env       any    `toml:"env"`
	ConfigDir string `toml:"config-dir"`
}

// Load is how the settings have claude launched, the same for a turn as for a program's Copy: any difference could miss
// the prompt cache. What they don't say is as in cfg. Its errors name the setting and never a value: the file may hold
// secrets, one may be in the wrong place, and a turn's error is recorded.
func Load(at Place, cfg Config) (Config, error) {
	if at.Dir != "" {
		path := filepath.Join(at.Dir, FileName)
		data, err := at.read(path)
		if err != nil {
			return Config{}, err
		}
		if err := cfg.take(data); err != nil {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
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

// read refuses to go on without a file that the server has seen, or a link to one: on the defaults, claude could run on
// another account, and wouldn't find the session's conversation.
func (at Place) read(path string) ([]byte, error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) && !slices.Contains(at.Seen, FileName) {
		return nil, nil
	}
	data, err := readSaved(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s is missing, and the hark server has seen it: put it back, or make an empty one for the defaults", path)
	}
	return data, err
}

// readSaved reads a file, and again if it is missing or empty, as it may be being saved.
func readSaved(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(bytes.TrimSpace(data)) == 0 {
		time.Sleep(saving)
		data, err = os.ReadFile(path)
	}
	return data, err
}

func (c *Config) take(data []byte) error {
	// Neither the error's text nor its last key: a value may be a secret, and with a quote missing it is taken for a key.
	if _, err := toml.Decode(string(data), &map[string]any{}); err != nil {
		at := toml.ParseError{}
		errors.As(err, &at)
		return fmt.Errorf("toml: line %d can't be read, from column %d on; what is there isn't shown, as it may be a secret", at.Position.Line, at.Position.Col)
	}
	var keys fileKeys
	file, err := toml.Decode(string(data), &keys)
	if err != nil {
		return err
	}
	var unknown []string
	for _, key := range file.Undecoded() {
		if len(key) == 1 || key[0] != "env" {
			unknown = append(unknown, key.String())
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("unknown keys %s", strings.Join(unknown, ", "))
	}
	if file.IsDefined("path") {
		if strings.TrimSpace(keys.Path) == "" {
			return errors.New("path is blank")
		}
		c.Path = keys.Path
	}
	if file.IsDefined("env") {
		env, ok := keys.Env.(map[string]any)
		if !ok {
			return errors.New("env is not a table")
		}
		for _, name := range slices.Sorted(maps.Keys(env)) {
			if name == "" || strings.ContainsAny(name, "=\x00") {
				return errors.New(`env: a variable's name is empty or has a "=" or a NUL in it`)
			}
			value, ok := env[name].(string)
			if !ok || strings.Contains(value, "\x00") {
				return fmt.Errorf("env.%s is not a string without NUL", name)
			}
			c.Env = append(c.Env, name+"="+value)
		}
	}
	if file.IsDefined("config-dir") {
		if !filepath.IsAbs(keys.ConfigDir) {
			return errors.New("config-dir is not an absolute path")
		}
		c.ConfigDir = keys.ConfigDir
	}
	return nil
}
