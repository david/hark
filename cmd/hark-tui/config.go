package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

const defaultTimeFormat = "%m/%d/%Y · %-I:%M %p"

type config struct {
	TimeFormat    string      `toml:"time_format"`
	SelectionMenu []menuEntry `toml:"selection_menu"`
}

type menuEntry struct {
	Key    string `toml:"key"`
	Insert string `toml:"insert"`
	Quote  bool   `toml:"quote"`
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

func (c config) menuItems() menu {
	var items menu
	for _, e := range c.SelectionMenu {
		items = append(items, menuItem{key: e.Key, insert: e.Insert, quote: e.Quote})
	}
	return items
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
	return c.checkSelectionMenu()
}

func (c config) checkSelectionMenu() error {
	used := map[string]bool{}
	for _, item := range menus["selection"] {
		used[item.key] = true
	}
	for i, e := range c.SelectionMenu {
		r, size := utf8.DecodeRuneInString(e.Key)
		var problem string
		switch {
		case e.Key == "":
			problem = "key is missing or empty"
		case size != len(e.Key) || !unicode.IsGraphic(r) || unicode.IsSpace(r):
			problem = fmt.Sprintf("key %q isn't one printable character other than a space", e.Key)
		case used[e.Key]:
			problem = fmt.Sprintf("key %q is already in the menu", e.Key)
		case strings.TrimSpace(e.Insert) == "":
			problem = "insert is missing or blank"
		}
		if problem != "" {
			return fmt.Errorf("selection_menu entry %d: %s", i+1, problem)
		}
		used[e.Key] = true
	}
	return nil
}
