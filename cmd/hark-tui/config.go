package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
)

const defaultTimeFormat = "%m/%d/%Y · %-I:%M %p"

type config struct {
	TimeFormat string `toml:"time_format"`
}

func defaultConfig() config { return config{TimeFormat: defaultTimeFormat} }

// loadConfig reads tui.toml, next to hark.toml. It is found here rather than with hark's settings package, since
// hark tui uses only the client packages.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := defaultConfig()
	dir := getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			return cfg, nil
		}
		dir = filepath.Join(home, ".config")
	}
	path := filepath.Join(dir, "hark", "tui.toml")
	meta, err := toml.DecodeFile(path, &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err == nil {
		err = cfg.check(meta)
	}
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func (c config) check(meta toml.MetaData) error {
	var unknown []string
	for _, key := range meta.Undecoded() {
		unknown = append(unknown, key.String())
	}
	switch {
	case len(unknown) > 0:
		return fmt.Errorf("unknown keys %s", strings.Join(unknown, ", "))
	case c.TimeFormat == "":
		return errors.New("time_format is empty")
	case strings.ContainsFunc(c.TimeFormat, unicode.IsControl):
		return errors.New("time_format has a line break or another control character")
	}
	if _, err := strftime(c.TimeFormat, time.Time{}); err != nil {
		return fmt.Errorf("time_format: %w", err)
	}
	return nil
}
