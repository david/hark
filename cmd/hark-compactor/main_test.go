package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hark/harktest"
	"hark/settings"
)

func noFile(name string) string {
	return map[string]string{"HOME": "/nonexistent"}[name]
}

func parse(args ...string) (options, error) {
	return program.Parse(args, noFile)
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
	want := options{Idle: settings.Duration{Duration: 55 * time.Minute}, Deadline: settings.Duration{Duration: 57 * time.Minute}, MinTokens: 100000, MaxTokens: 350000, MaxPercent: 50}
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
	path := harktest.ExampleSettings(t, "hark.toml")
	harktest.WantTableKeys(t, path, "compactor", options{})
	got, err := parse("--config", path)
	want := program.Defaults()
	want.Server = "http://100.x.y.z:7070"
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestAFlagWinsOverTheFile(t *testing.T) {
	path := writeSettings(t, "[compactor]\nidle = \"30m\"\nmin-tokens = 0\nchildren = true\nmax-tokens = 200000\n")
	got, err := parse("--config", path, "--idle", "40m", "--children=false")
	want := program.Defaults()
	want.Idle.Duration, want.MinTokens, want.MaxTokens = 40*time.Minute, 0, 200000
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestAMistakeInTheTableIsRefused(t *testing.T) {
	for content, want := range map[string]string{
		"[compacter]\nidle = \"30m\"\n":        "unknown tables compacter: want server, bash, context, stream, claude, compactor, titler\n",
		"[Compactor]\nidle = \"30m\"\n":        "unknown tables Compactor: ",
		"[compactor]\nidel = \"30m\"\n":        "unknown keys compactor.idel\n",
		"[compactor]\nidle = 55\n":             `(last key "compactor.idle"): invalid duration "55": want a Go duration such as 55m`,
		"[compactor]\nmin-tokens = \"100k\"\n": `(last key "compactor.min-tokens"): incompatible types`,
		"[compactor]\nserver = \"h:7070\"\n":   `"h:7070" is neither http://host:port nor a socket's absolute path`,
		"[compactor]\nidle = \"58m\"\n":        "invalid --deadline 57m0s: want more than --idle, 58m0s (settings come from the flags, then [compactor] in ",
	} {
		if code, _, stderr := runArgs("--config", writeSettings(t, content)); code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("%q: %d %q, want 2 %q", content, code, stderr, want)
		}
	}
}

func TestAMistakeInAnotherTableIsIgnored(t *testing.T) {
	path := writeSettings(t, "[server]\nmodle = 3\n[titler]\nllm = 4\n")
	if got, err := parse("--config", path); err != nil || got != program.Defaults() {
		t.Errorf("got %+v, %v", got, err)
	}
}

func writeSettings(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hark.toml")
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
