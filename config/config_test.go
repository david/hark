package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"hark/harktest"
	"hark/runner/bash"
	"hark/runner/protocol"
	"hark/settings"
)

func TestAMissingFileMeansTheDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "hark.toml"), false)
	if err != nil || !reflect.DeepEqual(cfg, Default()) || cfg.MaxOutput != 30<<10 {
		t.Errorf("got %+v, %v", cfg, err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "hark.toml"), true); err == nil {
		t.Error("a missing --config file loaded, want an error")
	}
}

func TestBashMiddlewareAndMaxOutputAreRead(t *testing.T) {
	cfg, err := Load(write(t, `
[bash]
middleware = [
  { sh = 'tee -a audit.jsonl | "$@"' },
  "hark-mw-guard",
]
max-output = "4KiB"
`), true)
	want := Default()
	want.Middleware, want.MaxOutput = []protocol.Middleware{{Sh: `tee -a audit.jsonl | "$@"`}, {Program: "hark-mw-guard"}}, 4096
	if err != nil || !reflect.DeepEqual(cfg, want) {
		t.Errorf("got %+v, %v; want %+v", cfg, err, want)
	}
}

func TestContextListsReplaceTheDefaults(t *testing.T) {
	cfg, err := Load(write(t, "[context]\nfiles = [\"RULES.md\"]\n"), true)
	if err != nil || !reflect.DeepEqual(cfg.ContextFiles, []string{"RULES.md"}) || !reflect.DeepEqual(cfg.ContextSkills, []string{".agents/skills", ".claude/skills"}) {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

func TestTheTextFlushIntervalIsADuration(t *testing.T) {
	cfg, err := Load(write(t, "[stream]\ntext-flush = \"0s\"\n"), true)
	if err != nil || cfg.TextFlush != 0 || Default().TextFlush != 150*time.Millisecond {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

func TestTheClaudeSectionIsRead(t *testing.T) {
	cfg, err := Load(write(t, "[claude]\npath = \"/opt/claude\"\nidle-timeout = \"30s\"\nconfig-dir = \"/c\"\nenv = { B = \"2\", A = \"1\" }\n"), true)
	want := Claude{Path: "/opt/claude", Env: []string{"A=1", "B=2"}, IdleTimeout: 30 * time.Second, ConfigDir: "/c"}
	if err != nil || !reflect.DeepEqual(cfg.Claude, want) || Default().Claude.Path != "" {
		t.Errorf("got %+v, %v; want %+v", cfg.Claude, err, want)
	}
}

func TestTheServerSectionIsRead(t *testing.T) {
	cfg, err := Load(write(t, `
[server]
listen = "100.64.0.1:7070"
model = "sonnet"
effort = "high"
socket = "/run/hark.sock"
db = "/data/hark.db"
extra-path = ["/opt/a/bin", "/opt/b/bin"]
`), true)
	want := Server{Listen: "100.64.0.1:7070", Model: "sonnet", Effort: "high", Socket: "/run/hark.sock", DB: "/data/hark.db", ExtraPath: []settings.Dir{"/opt/a/bin", "/opt/b/bin"}}
	if err != nil || !reflect.DeepEqual(cfg.Server, want) {
		t.Errorf("got %+v, %v; want %+v", cfg.Server, err, want)
	}
}

func TestOtherProgramsTablesAreLeftToThem(t *testing.T) {
	cfg, err := Load(write(t, "[compactor]\nidle = \"40m\"\n[titler]\nllm = \"x\"\n"), true)
	if err != nil || !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("got %+v, %v", cfg, err)
	}
}

func TestMalformedFilesAreRefused(t *testing.T) {
	for content, want := range map[string]string{
		"[bash]\ntimeout = 3\n":                  "unknown keys bash.timeout",
		"[server]\ntoken = \"x\"\n":              "unknown keys server.token",
		"[server]\nlisten = \"100.64.0.1\"\n":    `server.listen: "100.64.0.1" is not host:port`,
		"[server]\nmodel = \"\"\n":               `server.model: invalid model name ""`,
		"[server]\neffort = \"turbo\"\n":         `server.effort: invalid effort "turbo"`,
		"[server]\nsocket = \"hark.sock\"\n":     `server.socket: "hark.sock" is not an absolute path`,
		"[server]\ndb = \"~/hark.db\"\n":         `server.db: "~/hark.db" is not an absolute path`,
		"[server]\nextra-path = [\"/a:/b\"]\n":   `(last key "server.extra-path"): "/a:/b" is not the absolute path of one directory`,
		"[compacter]\nidle = \"40m\"\n":          "unknown tables compacter: want server, bash,",
		"[Server]\nmodel = \"x\"\n":              "unknown tables Server",
		"idle = 3\n":                             "unknown tables idle",
		"[other]\n":                              "unknown tables other",
		"[bash]\nmiddleware = [{ run = 'x' }]\n": "bash.middleware[0]: want a program name or { sh = '...' }",
		"[bash]\nmiddleware = [3]\n":             "bash.middleware[0]: want a program name or { sh = '...' }",
		"[bash]\nmax-output = \"1MB\"\n":         `bash.max-output: invalid size "1MB"`,
		"[bash\n":                                "toml:",
		"[stream]\ntext-flush = \"soon\"\n":      `stream.text-flush: invalid duration "soon"`,
		"[claude]\nthinking = \"disabled\"\n":    "unknown keys claude.thinking",
		"[claude]\nmodel = \"opus\"\n":           "unknown keys claude.model",
		"[claude]\nidle-timeout = \"0s\"\n":      "claude.idle-timeout: want a positive Go duration",
		"[claude]\nconfig-dir = \"c\"\n":         "claude.config-dir is not an absolute path",
	} {
		if _, err := Load(write(t, content), true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
}

func TestAMistakeInTheClaudeTableIsNamedWithoutItsValue(t *testing.T) {
	for content, want := range map[string]string{
		"config-dir = 'hunter2'":             "claude.config-dir",
		"idle-timeout = 'hunter2'":           "claude.idle-timeout",
		"env = { 'TOKEN=hunter2' = '' }":     "claude.env",
		"env = 'hunter2'":                    "claude.env",
		"env = { TOKEN = ['hunter2'] }":      "claude.env.TOKEN",
		"path = { hunter2 = 'hunter2' }":     "claude.path",
		"env = ['TOKEN=hunter2']":            "claude.env",
		"token = 'hunter2'":                  "claude.token",
		"env = { TOKEN = 'hunter2\nSTOP = 1": "line 2",
	} {
		if _, err := Load(write(t, "[claude]\n"+content+"\n"), true); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: got %v, want it to name %s alone", content, err, want)
		}
	}
}

func TestEntriesWrapTheChainOutermostFirst(t *testing.T) {
	got := bash.ChainArgv([]protocol.Middleware{{Sh: `"$@"`}, {Program: "guard"}}, []string{"hark", "mw", "exec"})
	if want := []string{"sh", "-c", `"$@"`, "sh", "guard", "hark", "mw", "exec"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheExampleFileHasEverySettingWithItsDefault(t *testing.T) {
	if cfg, err := Load("../doc/examples/hark.toml", true); err != nil || !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("as it is, it gives %+v, %v; want the defaults", cfg, err)
	}
	path := harktest.ExampleSettings(t)
	var tables file
	for table, keys := range map[string]any{"server": tables.Server, "bash": tables.Bash, "context": tables.Context, "stream": tables.Stream, "claude": tables.Claude} {
		harktest.WantTableKeys(t, path, table, keys)
	}
	got, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	// What has no fixed default is given as an example.
	want := Default()
	want.Server, want.Middleware = got.Server, got.Middleware
	want.Claude.Path, want.Claude.ConfigDir, want.Claude.Env = "claude", got.Claude.ConfigDir, got.Claude.Env
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hark.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
