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

	"github.com/BurntSushi/toml"

	"hark/client"
)

type options struct {
	Server      address  `toml:"server"`
	LLM         string   `toml:"llm"`
	Schedule    schedule `toml:"schedule"`
	Prompt      file     `toml:"prompt"`
	State       file     `toml:"state"`
	ExtraPath   []dir    `toml:"extra-path"`
	printPrompt bool
}

func defaults() options { return options{Schedule: schedule{1, 2, 4, 8}} }

// parseSettings takes them from the flags, then from the file, titler.toml unless --config names another.
func parseSettings(args []string, getenv func(string) string) (options, error) {
	opts := defaults()
	path, err := parseFlags(args, &opts)
	if err != nil {
		return opts, err
	}
	named := path != ""
	if !named {
		if path, err = defaultPath(getenv, "XDG_CONFIG_HOME", ".config", "hark/titler.toml"); err != nil {
			return opts, err
		}
	}
	if opts.printPrompt {
		return opts, nil
	}
	opts = defaults()
	set, err := readSettings(path, named, &opts)
	if err != nil {
		return opts, fmt.Errorf("%s: %w", path, err)
	}
	if old := filepath.Join(filepath.Dir(path), "hark.toml"); !set && !named {
		if data, _ := os.ReadFile(old); client.HasTable(data, "titler") {
			return opts, fmt.Errorf("the settings in the [titler] table of %s aren't read any more: move them to %s, without the heading, or delete the table", old, path)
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
	flags.StringVar(&opts.LLM, "llm", opts.LLM, "")
	flags.Var(&opts.Schedule, "schedule", "")
	flags.StringVar((*string)(&opts.Prompt), "prompt", string(opts.Prompt), "")
	flags.StringVar((*string)(&opts.State), "state", string(opts.State), "")
	flags.BoolVar(&opts.printPrompt, "print-prompt", false, "")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return config, nil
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
	meta, err := toml.Decode(string(data), opts)
	if err != nil {
		return false, err
	}
	var unknown []string
	for _, key := range meta.Undecoded() {
		unknown = append(unknown, key.String())
	}
	if len(unknown) > 0 {
		return false, fmt.Errorf("unknown keys %s", strings.Join(unknown, ", "))
	}
	return len(meta.Keys()) > 0, nil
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

type file string

func (f *file) UnmarshalText(text []byte) error {
	if !filepath.IsAbs(string(text)) {
		return errors.New("want an absolute path")
	}
	*f = file(text)
	return nil
}

// dir is a directory for PATH.
type dir string

func (d *dir) UnmarshalText(text []byte) error {
	if !filepath.IsAbs(string(text)) || strings.ContainsRune(string(text), os.PathListSeparator) {
		return errors.New("want the absolute path of one directory")
	}
	*d = dir(text)
	return nil
}

// extendPath adds dirs at the end of this process's PATH, which the commands it runs inherit.
func extendPath(dirs []dir) error {
	if len(dirs) == 0 {
		return nil
	}
	path := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range dirs {
		path = append(path, string(dir))
	}
	return os.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
}
