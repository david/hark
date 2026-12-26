package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// writeConfig writes a tui.toml in a config folder of its own and returns the env that names it.
func writeConfig(t *testing.T, content string) (env map[string]string, path string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, "hark", "tui.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"XDG_CONFIG_HOME": dir}, path
}

func getenv(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func TestTheTimeFormatComesFromTuiToml(t *testing.T) {
	xdg, _ := writeConfig(t, `time_format = "%H"`)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "hark"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "hark", "tui.toml"), []byte(`time_format = "%M"`), 0o600); err != nil {
		t.Fatal(err)
	}
	empty, _ := writeConfig(t, "# nothing set\n")
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"XDG_CONFIG_HOME":  {map[string]string{"XDG_CONFIG_HOME": xdg["XDG_CONFIG_HOME"], "HOME": home}, "%H"},
		"HOME":             {map[string]string{"HOME": home}, "%M"},
		"no file":          {map[string]string{"HOME": t.TempDir()}, defaultTimeFormat},
		"no key":           {empty, defaultTimeFormat},
		"neither variable": {map[string]string{}, defaultTimeFormat},
	} {
		cfg, err := loadConfig(getenv(c.env))
		if err != nil || cfg.TimeFormat != c.want {
			t.Errorf("%s: got %q, %v; want %q", name, cfg.TimeFormat, err, c.want)
		}
	}
}

func TestABadTuiTomlStopsTheTUINamingTheFileAndTheProblem(t *testing.T) {
	for name, c := range map[string]struct{ content, problem string }{
		"an unknown key":   {`time_fromat = "%H"`, "unknown keys time_fromat"},
		"an unknown table": {"[tui]\ntime_format = \"%H\"", "unknown keys tui"},
		"bad TOML":         {`time_format = `, "toml: "},
		"a wrong type":     {`time_format = 5`, "time_format"},
		"an empty format":  {`time_format = ""`, "time_format is empty"},
		"a line break":     {`time_format = "%H\n%M"`, "line break"},
		"an unknown code":  {`time_format = "%H %q"`, "time_format: unknown code %q"},
		"a trailing %":     {`time_format = "%H %"`, `a "%" ends it`},

		"no insert":         {"[[selection_menu]]\nkey = \"w\"", "selection_menu entry 1: insert is missing or blank"},
		"a blank insert":    {"[[selection_menu]]\nkey = \"w\"\ninsert = \" \\n \"", "insert is missing or blank"},
		"no menu key":       {"[[selection_menu]]\ninsert = \"a\"", "key is missing or empty"},
		"a long key":        {"[[selection_menu]]\nkey = \"ww\"\ninsert = \"a\"", `key "ww" isn't one printable character`},
		"a space key":       {"[[selection_menu]]\nkey = \" \"\ninsert = \"a\"", `key " " isn't one printable character`},
		"a control key":     {"[[selection_menu]]\nkey = \"\\t\"\ninsert = \"a\"", `key "\t" isn't one printable character`},
		"c":                 {"[[selection_menu]]\nkey = \"c\"\ninsert = \"a\"", `key "c" is already in the menu`},
		"q":                 {"[[selection_menu]]\nkey = \"q\"\ninsert = \"a\"", `key "q" is already in the menu`},
		"a key used twice":  {"[[selection_menu]]\nkey = \"w\"\ninsert = \"a\"\n[[selection_menu]]\nkey = \"w\"\ninsert = \"b\"", `entry 2: key "w" is already in the menu`},
		"an unknown member": {"[[selection_menu]]\nkey = \"w\"\ninsert = \"a\"\nlabel = \"b\"", "unknown keys selection_menu.label"},
	} {
		t.Run(name, func(t *testing.T) {
			env, path := writeConfig(t, c.content)
			var stderr strings.Builder
			// No server: the file is refused before one is needed, so no session is left behind.
			code := run(nil, environment{getenv: getenv(env), stdout: &strings.Builder{}, stderr: &stderr, terminal: true, run: func(*model) error {
				t.Error("the screen opened")
				return nil
			}})
			got := stderr.String()
			if code != 1 || !strings.HasPrefix(got, "error: "+path+": ") || !strings.Contains(got, c.problem) {
				t.Errorf("exit %d, stderr %q; want 1, %s and %q", code, got, path, c.problem)
			}
		})
	}
}

func TestTheStrftimeCodes(t *testing.T) {
	at := time.Date(2026, 3, 5, 14, 7, 9, 0, time.FixedZone("CET", 3600))
	for format, want := range map[string]string{
		"%Y %y %m %d %e|":    "2026 26 03 05  5|",
		"%b %B %a %A":        "Mar March Thu Thursday",
		"%H %I %M %S %p %Z":  "14 02 07 09 PM CET",
		"100%% %%Y":          "100% %Y",
		"Jan 2 15:04 2006 ·": "Jan 2 15:04 2006 ·",
		"_%Y_2 MST PM":       "_2026_2 MST PM",
		defaultTimeFormat:    "03/05/2026 · 2:07 PM",
		"%-y %-m %-d":        "26 3 5",
		"%-H %-I %-M %-S":    "14 2 7 9",
	} {
		if got, err := strftime(format, at); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", format, got, err, want)
		}
	}
	for _, format := range []string{"%", "%q", "%-", "%-Y", "%-e", "%-a", "%-p", "%-%", "%--d", "%-q", "%é", "a %"} {
		if got, err := strftime(format, at); err == nil {
			t.Errorf("%q: got %q, want an error", format, got)
		}
	}
}

func TestTheFlagDropsOnlyTheLeadingZero(t *testing.T) {
	at := time.Date(2005, 10, 20, 0, 0, 0, 0, time.UTC)
	if got, err := strftime("%-y %-m %-d %-H %-I %-M %-S", at); err != nil || got != "5 10 20 0 12 0 0" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestTheDefaultTimeIsOnATwelveHourClock(t *testing.T) {
	for hour, want := range map[int]string{0: "12:05 AM", 9: "9:05 AM", 12: "12:05 PM", 14: "2:05 PM", 23: "11:05 PM"} {
		got := clock{defaultTimeFormat, time.UTC}.stamp(time.Date(2026, 1, 2, hour, 5, 0, 0, time.UTC))
		if want := "01/02/2026 · " + want; got != want {
			t.Errorf("at %d:05, got %q, want %q", hour, got, want)
		}
	}
}

var commented = regexp.MustCompile(`(?m)^#([a-z_]+ = |\[\[)`)

func TestTheExampleTuiTomlHoldsTheDefaults(t *testing.T) {
	data, err := os.ReadFile("../../doc/examples/tui.toml")
	if err != nil {
		t.Fatal(err)
	}
	if !commented.Match(data) {
		t.Fatal("no commented setting in the example")
	}
	env, _ := writeConfig(t, string(commented.ReplaceAll(data, []byte("$1"))))
	want := defaultConfig()
	want.SelectionMenu = []menuEntry{{"w", "wdym?", true}, {"y", "yes", true}}
	if cfg, err := loadConfig(getenv(env)); err != nil || !reflect.DeepEqual(cfg, want) {
		t.Errorf("got %+v, %v; want %+v", cfg, err, want)
	}
	if !strings.Contains(usage, `time_format = "`+defaultTimeFormat+`"`) {
		t.Error("the help doesn't give the default")
	}
}
