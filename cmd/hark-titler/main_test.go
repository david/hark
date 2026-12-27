package main

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"hark/client/clienttest"
)

func noFile(name string) string {
	return map[string]string{"HOME": "/nonexistent"}[name]
}

func runArgs(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, noFile, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestHelp(t *testing.T) {
	code, out, _ := runArgs("--help")
	if code != 0 || !strings.HasPrefix(out, "hark titler: ") {
		t.Errorf("--help: %d %q", code, out)
	}
	code, out, _ = runArgs("--print-prompt")
	if code != 0 || out != builtinPrompt {
		t.Errorf("--print-prompt: %d %q", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "error: " + noLLM + "\n"},
		{[]string{"--llm", " "}, "error: " + noLLM + "\n"},
		{[]string{"--llm", "x", "--schedule", "1,0"}, "error: invalid value \"1,0\" for flag -schedule: want positive turn numbers, such as 1,2,4,8\n"},
		{[]string{"--llm", "x", "extra"}, "error: unexpected argument \"extra\"\n"},
		{[]string{"--bogus"}, "error: flag provided but not defined: -bogus\n"},
	} {
		if code, _, stderr := runArgs(tc.args...); code != 2 || stderr != tc.want {
			t.Errorf("%q: %d %q, want 2 %q", tc.args, code, stderr, tc.want)
		}
	}
}

func TestTheExampleFileHasEverySettingWithItsDefault(t *testing.T) {
	path := clienttest.ExampleSettings(t, "../../doc/examples/titler.toml")
	var file map[string]any
	if _, err := toml.DecodeFile(path, &file); err != nil {
		t.Fatal(err)
	}
	clienttest.WantKeys(t, path, file, options{})
	got, err := parseSettings([]string{"--config", path}, noFile)
	if err != nil || !slices.Equal(got.Schedule, defaults().Schedule) || !strings.HasPrefix(got.LLM, "claude -p --model haiku --no-session-persistence ") {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestAMistakeInTheFileIsRefusedWithoutItsValue(t *testing.T) {
	for content, want := range map[string]string{
		"[titler]\nllm = \"hunter2\"\n":             "unknown keys titler, titler.llm\n",
		"lmm = \"hunter2\"\n":                       "unknown keys lmm\n",
		"llm = [\"hunter2\"]\n":                     `(last key "llm"): incompatible types`,
		"schedule = [1]\n":                          "no command to write the titles with. Add one to titler.toml",
		"llm = \"x\"\nschedule = [0]\n":             "invalid schedule [0]: want positive turn numbers",
		"llm = \"x\"\nprompt = \"hunter2.md\"\n":    `(last key "prompt"): want an absolute path`,
		"llm = \"x\"\nextra-path = [\"hunter2\"]\n": "want the absolute path of one directory",
		"llm = \"hunter2\n":                         "toml: line 1 can't be read, from column ",
	} {
		path := t.TempDir() + "/titler.toml"
		if err := writeFile(path, content); err != nil {
			t.Fatal(err)
		}
		if code, _, stderr := runArgs("--config", path); code != 2 || !strings.Contains(stderr, want) || strings.Contains(stderr, "hunter2") {
			t.Errorf("%q: %d %q, want 2 %q", content, code, stderr, want)
		}
	}
}

func TestSettingsThatAreLeftInHarkTOMLAreRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/hark", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(dir+"/hark/hark.toml", "[server]\nmodel = 'a mistake\n[titler]\nllm = 'hunter2'\n"); err != nil {
		t.Fatal(err)
	}
	getenv := func(name string) string { return map[string]string{"XDG_CONFIG_HOME": dir}[name] }
	_, err := parseSettings([]string{"--llm", "x"}, getenv)
	if want := "the settings in the [titler] table of " + dir + "/hark/hark.toml aren't read any more: move them to " + dir + "/hark/titler.toml, without the heading, or delete the table"; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
	if err := writeFile(dir+"/hark/titler.toml", "llm = 'y'\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := parseSettings(nil, getenv); err != nil || got.LLM != "y" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestABadPromptIsRefusedAtStart(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"HARK_SERVER": dir + "/s.sock", "HOME": dir}
	for text, want := range map[string]string{"{{.Nope}}": "can't evaluate field Nope", "{{": "unclosed action"} {
		path := dir + "/p.md"
		if err := writeFile(path, text); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		code := run(context.Background(), []string{"--llm", "x", "--prompt", path}, func(k string) string { return env[k] }, &bytes.Buffer{}, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%q: %d %q", text, code, stderr.String())
		}
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"Review PR 123\n":             "Review PR 123",
		"\n\n  \"Review PR 123.\"\nx": "Review PR 123",
		"'Fix the bug'":               "Fix the bug",
		"“Curly”":                     "Curly",
		"tab\there":                   "tab here",
		"":                            "",
		"  \n \"\" \n":                "",
		strings.Repeat("é", 250):      strings.Repeat("é", 200),
	} {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMessagesKeepTheFirstAndTheLatest(t *testing.T) {
	var all []string
	for i := range 20 {
		all = append(all, strings.Repeat("x", 600)+string(rune('a'+i)))
	}
	got := messages(all)
	if n := strings.Count(got, "<message>"); n != 16 {
		t.Errorf("%d messages, want 16", n)
	}
	if !strings.Contains(got, "<message>\n"+strings.Repeat("x", 500)+"…\n</message>") {
		t.Errorf("a message wasn't cut to 500 characters")
	}
}

func writeFile(path, text string) error {
	return os.WriteFile(path, []byte(text), 0o600)
}
