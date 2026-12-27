package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"hark/client/clienttest"
	"hark/runner/bash"
	"hark/runner/protocol"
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
	want := defaultsOfAFile()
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

func TestTheServerSectionIsRead(t *testing.T) {
	cfg, err := Load(write(t, `
[server]
listen = "100.64.0.1:7070"
model = "sonnet"
effort = "high"
socket = "/run/hark.sock"
db = "/data/hark.db"
extra-path = ["/opt/a/bin", "/opt/b/bin"]
idle-timeout = "30s"
`), true)
	want := Server{Listen: "100.64.0.1:7070", Model: "sonnet", Effort: "high", Socket: "/run/hark.sock", DB: "/data/hark.db", ExtraPath: []Dir{"/opt/a/bin", "/opt/b/bin"}, IdleTimeout: 30 * time.Second}
	if err != nil || !reflect.DeepEqual(cfg.Server, want) {
		t.Errorf("got %+v, %v; want %+v", cfg.Server, err, want)
	}
}

func TestTablesThatMovedAreLeftAlone(t *testing.T) {
	path := write(t, "[claude]\npath = 3\n[compactor]\n# idle = 1\n[titler.x]\nllm = 'x'\n[server]\nmodel = 'sonnet'\n")
	cfg, err := Load(path, true, "claude", "compactor", "titler")
	if err != nil || !reflect.DeepEqual(cfg.Leftover, []string{"claude", "titler"}) || cfg.Server.Model != "sonnet" {
		t.Errorf("got %+v, %v", cfg, err)
	}
	if _, err := Load(path, true, "claude", "titler"); err == nil || !strings.HasSuffix(err.Error(), "unknown tables compactor: want server, bash, context, stream") {
		t.Errorf("got %v", err)
	}
}

func TestAFileThatIsNotTOMLIsRefusedWithoutWhatItSays(t *testing.T) {
	for content, line := range map[string]string{
		"[claude.env]\nTOKEN = hunter2\n":          "line 2 ",
		"[claude.env]\nTOKEN = \"hunter2\n":        "line 2 ",
		"[claude.env]\nhunter2 = 1\nhunter2 = 2\n": "line 3 ",
		"[claude.env\nTOKEN = \"hunter2\"\n":       "line ",
	} {
		path := write(t, content)
		if _, err := Load(path, true, "claude"); err == nil || strings.Contains(err.Error(), "hunter2") || !strings.HasPrefix(err.Error(), path+": toml: "+line) {
			t.Errorf("%q: got %v", content, err)
		}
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
		"[compactor]\nidle = \"40m\"\n":          "unknown tables compactor: want server, bash,",
		"[Server]\nmodel = \"x\"\n":              "unknown tables Server",
		"idle = 3\n":                             "unknown tables idle",
		"[other]\n":                              "unknown tables other",
		"[bash]\nmiddleware = [{ run = 'x' }]\n": "bash.middleware[0]: want a program name or { sh = '...' }",
		"[bash]\nmiddleware = [3]\n":             "bash.middleware[0]: want a program name or { sh = '...' }",
		"[bash]\nmax-output = \"1MB\"\n":         `bash.max-output: invalid size "1MB"`,
		"[bash]\nmax-outptu = \"1KiB\"\n":        "unknown keys bash.max-outptu",
		"[bash\n":                                "toml:",
		"[stream]\ntext-flush = \"soon\"\n":      `stream.text-flush: invalid duration "soon"`,
		"[server]\nidle-timeout = \"0s\"\n":      `server.idle-timeout: "0s" is not a positive Go duration`,
	} {
		if _, err := Load(write(t, content), true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", content, err, want)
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
	if cfg, err := Load("../doc/examples/hark.toml", true); err != nil || !reflect.DeepEqual(cfg, defaultsOfAFile()) {
		t.Errorf("as it is, it gives %+v, %v; want the defaults", cfg, err)
	}
	path := clienttest.ExampleSettings(t, "../doc/examples/hark.toml")
	var file map[string]map[string]any
	if _, err := toml.DecodeFile(path, &file); err != nil {
		t.Fatal(err)
	}
	var raw tables
	for table, keys := range map[string]any{"server": raw.Server, "bash": raw.Bash, "context": raw.Context, "stream": raw.Stream} {
		clienttest.WantKeys(t, "["+table+"]", file[table], keys)
	}
	got, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	// What has no fixed default is given as an example.
	want := defaultsOfAFile()
	idle := want.Server.IdleTimeout
	want.Server, want.Middleware = got.Server, got.Middleware
	want.Server.IdleTimeout = idle
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func defaultsOfAFile() Config {
	cfg := Default()
	cfg.Found = true
	return cfg
}

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hark.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
