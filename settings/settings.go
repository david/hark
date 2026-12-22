// Package settings lets a program take its settings from its own table of hark.toml, with flags that win.
package settings

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	CredentialsDirectory = "CREDENTIALS_DIRECTORY"
	TokenCredential      = "hark-server-token"
)

// The top-level tables of hark.toml. PolicyTables are checked by the program they are named after.
var (
	ServerTables = []string{"server", "bash", "context", "stream", "claude"}
	PolicyTables = []string{"compactor", "titler"}
)

// CheckTables refuses a table no program reads: a misspelt one would silently leave its program on the defaults.
func CheckTables(meta toml.MetaData) error {
	known := slices.Concat(ServerTables, PolicyTables)
	var unknown []string
	for _, key := range meta.Keys() {
		if !slices.Contains(known, key[0]) && !slices.Contains(unknown, key[0]) {
			unknown = append(unknown, key[0])
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("unknown tables %s: want %s", strings.Join(unknown, ", "), strings.Join(known, ", "))
	}
	return nil
}

func DefaultPath(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "hark", "hark.toml"), nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", errors.New("no hark.toml path: neither XDG_CONFIG_HOME nor HOME is set")
	}
	return filepath.Join(home, ".config", "hark", "hark.toml"), nil
}

// Program describes a program's settings: T's toml tags are the table's keys. Defaults is a function because decoding
// a file writes into the slices it is given.
type Program[T any] struct {
	Table    string
	Defaults func() T
	Flags    func(*flag.FlagSet, *T)
	Check    func(T) error
}

// Parse adds a --config flag, which names the file.
func (p Program[T]) Parse(args []string, getenv func(string) string) (T, error) {
	opts := p.Defaults()
	path, err := p.parseFlags(args, &opts)
	if err != nil {
		return opts, err
	}
	explicit := path != ""
	if !explicit {
		if path, err = DefaultPath(getenv); err != nil {
			return opts, err
		}
	}
	opts = p.Defaults()
	found, err := load(path, explicit, p.Table, &opts)
	if err != nil {
		return opts, err
	}
	// Again, over the file's values, so that a given flag wins.
	if _, err := p.parseFlags(args, &opts); err != nil {
		return opts, err
	}
	if err := p.Check(opts); err != nil {
		if found {
			return opts, fmt.Errorf("%w (settings come from the flags, then [%s] in %s)", err, p.Table, path)
		}
		return opts, err
	}
	return opts, nil
}

func (p Program[T]) parseFlags(args []string, opts *T) (config string, err error) {
	flags := flag.NewFlagSet(p.Table, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&config, "config", "", "")
	p.Flags(flags, opts)
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return config, nil
}

// load decodes only the program's own table, so a mistake inside another's doesn't stop it.
func load(path string, explicit bool, table string, into any) (bool, error) {
	var tables map[string]toml.Primitive
	meta, err := toml.DecodeFile(path, &tables)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if err := CheckTables(meta); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	own, found := tables[table]
	if !found {
		return false, nil
	}
	if err := meta.PrimitiveDecode(own, into); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	var unknown []string
	for _, key := range meta.Undecoded() {
		if key[0] == table {
			unknown = append(unknown, key.String())
		}
	}
	if len(unknown) > 0 {
		return false, fmt.Errorf("%s: unknown keys %s", path, strings.Join(unknown, ", "))
	}
	return true, nil
}

// ClientEnv is getenv for a client of the server: HARK_SERVER falls back to the file's server, and HARK_SERVER_TOKEN
// to the systemd credential.
func ClientEnv(getenv func(string) string, server Server) (func(string) string, error) {
	token, err := Token(getenv)
	if err != nil {
		return nil, err
	}
	return func(name string) string {
		value := getenv(name)
		switch {
		case name == "HARK_SERVER" && value == "":
			return string(server)
		case name == "HARK_SERVER_TOKEN":
			return token
		}
		return value
	}, nil
}

// Token is HARK_SERVER_TOKEN, else the systemd credential's, else empty. A blank one counts as none.
func Token(getenv func(string) string) (string, error) {
	if token := getenv("HARK_SERVER_TOKEN"); strings.TrimSpace(token) != "" {
		return token, nil
	}
	dir := getenv(CredentialsDirectory)
	if dir == "" {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(dir, TokenCredential))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// The example units' credential is a lone newline when there is no credential file.
	if strings.TrimSpace(string(data)) == "" {
		return "", nil
	}
	return strings.TrimRight(string(data), "\r\n"), nil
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

// Dir is a directory for PATH.
type Dir string

func (d *Dir) UnmarshalText(text []byte) error {
	if !filepath.IsAbs(string(text)) || strings.ContainsRune(string(text), os.PathListSeparator) {
		return fmt.Errorf("%q is not the absolute path of one directory", text)
	}
	*d = Dir(text)
	return nil
}

type File string

func (f *File) UnmarshalText(text []byte) error {
	if !filepath.IsAbs(string(text)) {
		return fmt.Errorf("%q is not an absolute path", text)
	}
	*f = File(text)
	return nil
}

// Server is a server's address, as in HARK_SERVER.
type Server string

func (s *Server) UnmarshalText(text []byte) error {
	if !strings.HasPrefix(string(text), "http://") && !filepath.IsAbs(string(text)) {
		return fmt.Errorf("%q is neither http://host:port nor a socket's absolute path", text)
	}
	*s = Server(text)
	return nil
}

// Duration refuses a plain number, which toml would take as nanoseconds for a time.Duration.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(text []byte) error {
	value, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("invalid duration %q: want a Go duration such as 55m", text)
	}
	d.Duration = value
	return nil
}
