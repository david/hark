package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"hark/client"
)

type options struct {
	Server     address  `toml:"server"`
	Idle       duration `toml:"idle"`
	Deadline   duration `toml:"deadline"`
	MinTokens  int64    `toml:"min-tokens"`
	Children   bool     `toml:"children"`
	MaxTokens  int64    `toml:"max-tokens"`
	MaxPercent int64    `toml:"max-percent"`
}

func defaults() options {
	return options{
		Idle:       duration{55 * time.Minute},
		Deadline:   duration{57 * time.Minute},
		MinTokens:  100_000,
		MaxTokens:  350_000,
		MaxPercent: 50,
	}
}

// parseSettings takes them from the flags, then from the file, compactor.toml unless --config names another.
func parseSettings(args []string, getenv func(string) string) (options, error) {
	opts := defaults()
	path, err := parseFlags(args, &opts)
	if err != nil {
		return opts, err
	}
	named := path != ""
	if !named {
		if path, err = defaultPath(getenv); err != nil {
			return opts, err
		}
	}
	opts = defaults()
	set, err := readSettings(path, named, &opts)
	if err != nil {
		return opts, fmt.Errorf("%s: %w", path, err)
	}
	if old := filepath.Join(filepath.Dir(path), "hark.toml"); !set && !named {
		if data, _ := os.ReadFile(old); client.HasTable(data, "compactor") {
			return opts, fmt.Errorf("the settings in the [compactor] table of %s aren't read any more: move them to %s, without the heading, or delete the table", old, path)
		}
	}
	// Again, over the file's values, so that a given flag wins.
	if _, err := parseFlags(args, &opts); err != nil {
		return opts, err
	}
	if err := check(opts); err != nil {
		if set {
			return opts, fmt.Errorf("%w (settings come from the flags, then %s)", err, path)
		}
		return opts, err
	}
	return opts, nil
}

func parseFlags(args []string, opts *options) (config string, err error) {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&config, "config", "", "")
	flags.DurationVar(&opts.Idle.Duration, "idle", opts.Idle.Duration, "")
	flags.DurationVar(&opts.Deadline.Duration, "deadline", opts.Deadline.Duration, "")
	flags.Int64Var(&opts.MinTokens, "min-tokens", opts.MinTokens, "")
	flags.Int64Var(&opts.MaxTokens, "max-tokens", opts.MaxTokens, "")
	flags.Int64Var(&opts.MaxPercent, "max-percent", opts.MaxPercent, "")
	flags.BoolVar(&opts.Children, "children", opts.Children, "")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return config, nil
}

func defaultPath(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "hark", "compactor.toml"), nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", errors.New("no path for compactor.toml: neither XDG_CONFIG_HOME nor HOME is set")
	}
	return filepath.Join(home, ".config", "hark", "compactor.toml"), nil
}

// readSettings says whether the file sets anything. Its errors show no value.
func readSettings(path string, named bool, opts *options) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !named {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := toml.Decode(string(data), &map[string]any{}); err != nil {
		at := toml.ParseError{}
		errors.As(err, &at)
		return false, fmt.Errorf("toml: line %d can't be read, from column %d on", at.Position.Line, at.Position.Col)
	}
	file, err := toml.Decode(string(data), opts)
	if err != nil {
		return false, err
	}
	var unknown []string
	for _, key := range file.Undecoded() {
		unknown = append(unknown, key.String())
	}
	if len(unknown) > 0 {
		return false, fmt.Errorf("unknown keys %s", strings.Join(unknown, ", "))
	}
	return len(file.Keys()) > 0, nil
}

// address is a server's, as in HARK_SERVER.
type address string

func (a *address) UnmarshalText(text []byte) error {
	if !strings.HasPrefix(string(text), "http://") && !filepath.IsAbs(string(text)) {
		return errors.New("want http://host:port or a socket's absolute path")
	}
	*a = address(text)
	return nil
}

// duration refuses a plain number, which toml would take as nanoseconds for a time.Duration.
type duration struct{ time.Duration }

func (d *duration) UnmarshalText(text []byte) error {
	value, err := time.ParseDuration(string(text))
	if err != nil {
		return errors.New("want a Go duration such as 55m")
	}
	d.Duration = value
	return nil
}
