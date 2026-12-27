package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"hark/client/clienttest"
)

func noFile(name string) string {
	return map[string]string{"HOME": "/nonexistent"}[name]
}

func parse(args ...string) (options, error) {
	return parseSettings(args, noFile)
}

func runArgs(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, noFile, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestHelp(t *testing.T) {
	if code, out, _ := runArgs("--help"); code != 0 || !strings.HasPrefix(out, "hark compactor: ") {
		t.Errorf("--help: %d %q", code, out)
	}
}

func TestDefaults(t *testing.T) {
	want := options{Idle: duration{55 * time.Minute}, Deadline: duration{57 * time.Minute}, MinTokens: 100000, MaxTokens: 350000, MaxPercent: 50}
	if got, err := parse(); err != nil || got != want {
		t.Errorf("parse() = %+v, %v; want %+v", got, err, want)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"extra"}, "error: unexpected argument \"extra\"\n"},
		{[]string{"--bogus"}, "error: flag provided but not defined: -bogus\n"},
		{[]string{"--idle", "0s"}, "error: invalid --idle 0s: want more than 0\n"},
		{[]string{"--idle", "58m"}, "error: invalid --deadline 57m0s: want more than --idle, 58m0s\n"},
		{[]string{"--min-tokens", "-1"}, "error: invalid --min-tokens -1: want 0 or more\n"},
		{[]string{"--deadline", "61m"}, "error: invalid --deadline 1h1m0s: want at most 1h0m0s, when the prompt cache expires\n"},
		{[]string{"--max-tokens", "-1"}, "error: invalid --max-tokens -1: want a number of tokens, or 0 to turn it off\n"},
		{[]string{"--max-tokens", "99999"}, "error: invalid --max-tokens 99999: want at least --min-tokens, 100000, or 0 to turn it off\n"},
		{[]string{"--max-tokens", "350k"}, "error: invalid value \"350k\" for flag -max-tokens: parse error\n"},
		{[]string{"--max-percent", "-1"}, "error: invalid --max-percent -1: want 1 to 100, or 0 to turn it off\n"},
		{[]string{"--max-percent", "101"}, "error: invalid --max-percent 101: want 1 to 100, or 0 to turn it off\n"},
	} {
		if code, _, stderr := runArgs(tc.args...); code != 2 || stderr != tc.want {
			t.Errorf("%q: %d %q, want 2 %q", tc.args, code, stderr, tc.want)
		}
	}
}

func TestWhicheverSizeLimitIsReachedFirstCounts(t *testing.T) {
	for _, tc := range []struct {
		args            []string
		context, window int64
		want            bool
	}{
		{nil, 349_999, 1_000_000, false},
		{nil, 350_000, 1_000_000, true},
		{nil, 99_999, 200_000, false},
		{nil, 100_000, 200_000, true},
		{nil, 349_999, 0, false},
		{nil, 350_000, 0, true},
		{[]string{"--max-tokens", "0"}, 499_999, 1_000_000, false},
		{[]string{"--max-tokens", "0"}, 500_000, 1_000_000, true},
		{[]string{"--max-percent", "0"}, 199_999, 200_000, false},
		{[]string{"--max-percent", "0"}, 350_000, 1_000_000, true},
		{[]string{"--max-tokens", "0", "--max-percent", "0"}, 999_999, 1_000_000, false},
	} {
		opts, err := parse(tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		if got := opts.tooLarge(tc.context, tc.window); got != tc.want {
			t.Errorf("%q: %d of %d: %t, want %t", tc.args, tc.context, tc.window, got, tc.want)
		}
	}
}

func TestTheExampleFileHasEverySettingWithItsDefault(t *testing.T) {
	path := clienttest.ExampleSettings(t, "../../doc/examples/compactor.toml")
	var file map[string]any
	if _, err := toml.DecodeFile(path, &file); err != nil {
		t.Fatal(err)
	}
	clienttest.WantKeys(t, path, file, options{})
	got, err := parse("--config", path)
	want := defaults()
	want.Server = "http://100.x.y.z:7070"
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestAFlagWinsOverTheFile(t *testing.T) {
	path := writeSettings(t, "idle = \"30m\"\nmin-tokens = 0\nchildren = true\nmax-tokens = 200000\n")
	got, err := parse("--config", path, "--idle", "40m", "--children=false")
	want := defaults()
	want.Idle.Duration, want.MinTokens, want.MaxTokens = 40*time.Minute, 0, 200000
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestAMistakeInTheFileIsRefusedWithoutItsValue(t *testing.T) {
	for content, want := range map[string]string{
		"[compactor]\nidle = \"30m\"\n":   "unknown keys compactor, compactor.idle\n",
		"idel = \"30m\"\n":                "unknown keys idel\n",
		"idle = 55\n":                     `(last key "idle"): want a Go duration such as 55m`,
		"min-tokens = \"hunter2\"\n":      `(last key "min-tokens"): incompatible types`,
		"server = \"hunter2:7070\"\n":     "want http://host:port or a socket's absolute path",
		"children = false\nx = hunter2\n": "toml: line 2 can't be read, from column ",
		"idle = \"58m\"\n":                "invalid --deadline 57m0s: want more than --idle, 58m0s (settings come from the flags, then /",
	} {
		if code, _, stderr := runArgs("--config", writeSettings(t, content)); code != 2 || !strings.Contains(stderr, want) || strings.Contains(stderr, "hunter2") {
			t.Errorf("%q: %d %q, want 2 %q", content, code, stderr, want)
		}
	}
}

func TestSettingsThatAreLeftInHarkTOMLAreRefused(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, "hark", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "hark"), 0o700); err != nil {
		t.Fatal(err)
	}
	getenv := func(name string) string { return map[string]string{"XDG_CONFIG_HOME": dir}[name] }
	write("hark.toml", "[server]\nmodel = 'a mistake\n[compactor]\n# idle = '30m'\n")
	if got, err := parseSettings(nil, getenv); err != nil || got != defaults() {
		t.Errorf("an empty table: got %+v, %v", got, err)
	}
	write("hark.toml", "[compactor]\nidle = '31m'\n")
	for _, content := range []string{"", "# idle = '55m'\n"} {
		_, err := parseSettings(nil, getenv)
		if want := "the settings in the [compactor] table of " + dir + "/hark/hark.toml aren't read any more: move them to " + dir + "/hark/compactor.toml, without the heading, or delete the table"; err == nil || err.Error() != want {
			t.Errorf("got %v, want %s", err, want)
		}
		write("compactor.toml", content)
	}
	write("compactor.toml", "idle = '30m'\n")
	if got, err := parseSettings(nil, getenv); err != nil || got.Idle.Duration != 30*time.Minute {
		t.Errorf("got %+v, %v", got, err)
	}
}

func writeSettings(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "compactor.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExitsWhenThereIsNoServerAtStart(t *testing.T) {
	var stderr bytes.Buffer
	socket := t.TempDir() + "/s.sock"
	code := run(context.Background(), nil, func(key string) string { return map[string]string{"HARK_SERVER": socket, "HOME": "/nonexistent"}[key] }, &bytes.Buffer{}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "no hark server at") {
		t.Errorf("%d %q", code, stderr.String())
	}
}
