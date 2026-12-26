package claude

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"hark/runner/protocol"
)

func settingsFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hark.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheClaudeTableIsReadOverTheDefaults(t *testing.T) {
	t.Setenv("PATH", "/nonexistent")
	defaults := Config{Path: "/default/claude", MaxOutput: 7}
	for path, want := range map[string]Config{
		"": defaults,
		settingsFile(t, "[server]\nnobody = 'checks this here'\n[bash]\nmax-output = 3\n"):                         defaults,
		settingsFile(t, "[claude]\npath = \"/opt/claude\"\nconfig-dir = \"/c\"\nenv = { B = \"2\", A = \"1\" }\n"): {Path: "/opt/claude", ConfigDir: "/c", Env: []string{"A=1", "B=2"}, MaxOutput: 7},
	} {
		if got, err := Load(path, defaults); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v; want %+v", got, err, want)
		}
	}
	if got, err := Load("", Config{}); err != nil || got.Path != "claude" {
		t.Errorf("got %+v, %v; want claude, which isn't on PATH", got, err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if got, err := Load("", Config{}); err != nil || got.Path != filepath.Join(bin, "claude") {
		t.Errorf("got %+v, %v; want the claude on PATH", got, err)
	}
}

func TestAFileThatTheServerHadIsNeverTakenForNone(t *testing.T) {
	const content = "[claude]\nconfig-dir = '/c'\n"
	missing := filepath.Join(t.TempDir(), "hark.toml")
	if _, err := Load(missing, Config{}); err == nil || !strings.HasPrefix(err.Error(), missing+" is missing") {
		t.Errorf("got %v", err)
	}
	if got, err := Load(settingsFile(t, ""), Config{ConfigDir: "/default"}); err != nil || got.ConfigDir != "/default" {
		t.Errorf("got %+v, %v; want an empty file taken as it is", got, err)
	}
	for name, path := range map[string]string{"missing": missing, "empty": settingsFile(t, "")} {
		saved := make(chan error)
		go func() {
			time.Sleep(saving / 4)
			saved <- os.WriteFile(path, []byte(content), 0o600)
		}()
		if got, err := Load(path, Config{}); err != nil || got.ConfigDir != "/c" {
			t.Errorf("%s while it is saved: got %+v, %v", name, got, err)
		}
		if err := <-saved; err != nil {
			t.Fatal(err)
		}
	}
}

func TestAMistakeInTheClaudeTableIsNamedWithoutItsValue(t *testing.T) {
	for content, want := range map[string]string{
		"path = ' '":                           "claude.path is blank",
		"path = { hunter2 = 'hunter2' }":       "claude.path",
		"config-dir = 'hunter2'":               "claude.config-dir is not an absolute path",
		"idle-timeout = 'hunter2'":             "claude.idle-timeout is now a setting of the server: move it to the [server] table",
		"env = 'hunter2'":                      "claude.env is not a table",
		"env = ['TOKEN=hunter2']":              "claude.env is not a table",
		"env = { 'TOKEN=hunter2' = '' }":       "claude.env: a variable's name",
		"env = { TOKEN = ['hunter2'] }":        "claude.env.TOKEN is not a string",
		"env = { TOKEN = \"hunter2\\u0000\" }": "claude.env.TOKEN is not a string",
		"token = 'hunter2'":                    "unknown keys claude.token",
		"model = 'opus'":                       "unknown keys claude.model",
		"env = { TOKEN = 'hunter2\nSTOP = 1":   "line 2",
	} {
		path := settingsFile(t, "[claude]\n"+content+"\n")
		_, err := Load(path, Config{})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), path+": ") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
}

func TestAnotherRuntimeIsRefused(t *testing.T) {
	if _, err := open(protocol.Start{Runtime: "other"}, Config{}, slog.New(slog.DiscardHandler)); err == nil || err.Error() != "hark-claude has no runtime other" {
		t.Errorf("got %v", err)
	}
}
