package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Name is the file's.
const Name = "hark.toml"

func DefaultPath(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "hark", Name), nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", errors.New("no hark.toml path: neither XDG_CONFIG_HOME nor HOME is set")
	}
	return filepath.Join(home, ".config", "hark", Name), nil
}

// tables are the file's, as it is written.
type tables struct {
	Server struct {
		Listen      string `toml:"listen"`
		Model       string `toml:"model"`
		Effort      string `toml:"effort"`
		Socket      string `toml:"socket"`
		DB          string `toml:"db"`
		ExtraPath   []Dir  `toml:"extra-path"`
		IdleTimeout string `toml:"idle-timeout"`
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
}

// read decodes the file at path, if there is one, and leaves out the tables called moved. Without it, set is nil.
func read(path string, explicit bool, moved []string) (raw tables, set *toml.MetaData, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return raw, nil, nil
	}
	if err != nil {
		return raw, nil, fmt.Errorf("%s: %w", path, err)
	}
	var all map[string]toml.Primitive
	meta, err := toml.Decode(string(data), &all)
	if err != nil {
		// Neither the error's text nor its last key: a value may be a secret, and with a quote missing it is taken for a key.
		at := toml.ParseError{}
		errors.As(err, &at)
		return raw, nil, fmt.Errorf("%s: toml: line %d can't be read, from column %d on; what is there isn't shown, as it may be a secret", path, at.Position.Line, at.Position.Col)
	}
	known := map[string]any{"server": &raw.Server, "bash": &raw.Bash, "context": &raw.Context, "stream": &raw.Stream}
	var unknown []string
	for _, key := range meta.Keys() {
		if name := key[0]; known[name] == nil && !slices.Contains(moved, name) && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return raw, nil, fmt.Errorf("%s: unknown tables %s: want server, bash, context, stream", path, strings.Join(unknown, ", "))
	}
	for name, into := range known {
		if table, ok := all[name]; ok {
			if err := meta.PrimitiveDecode(table, into); err != nil {
				return raw, nil, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	for _, key := range meta.Undecoded() {
		if known[key[0]] != nil && !(len(key) > 2 && key[0] == "bash" && key[1] == "middleware") {
			unknown = append(unknown, key.String())
		}
	}
	if len(unknown) > 0 {
		return raw, nil, fmt.Errorf("%s: unknown keys %s", path, strings.Join(unknown, ", "))
	}
	return raw, &meta, nil
}

// Dir is a directory for PATH.
type Dir string

func (d *Dir) UnmarshalText(text []byte) error {
	if !filepath.IsAbs(string(text)) || strings.ContainsRune(string(text), os.PathListSeparator) {
		return fmt.Errorf("%q is not the absolute path of one directory", text)
	}
	*d = Dir(text)
	return nil
}

// ExtendPath adds dirs at the end of this process's PATH, which the commands it runs inherit.
func ExtendPath(dirs []Dir) error {
	if len(dirs) == 0 {
		return nil
	}
	path := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range dirs {
		path = append(path, string(dir))
	}
	return os.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
}
