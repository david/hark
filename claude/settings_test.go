package claude

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"hark/client/clienttest"
	"hark/runner/protocol"
)

// settings is a server's directory with files, given as names and contents.
func settings(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		if err := os.WriteFile(filepath.Join(dir, files[i]), []byte(files[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTheSettingsAreReadOverTheDefaults(t *testing.T) {
	t.Setenv("PATH", "/nonexistent")
	defaults := Config{Path: "/default/claude", MaxOutput: 7}
	set := Config{Path: "/opt/claude", ConfigDir: "/c", Env: []string{"A=1", "B=2"}, MaxOutput: 7}
	const all = "path = '/opt/claude'\nconfig-dir = '/c'\n[env]\nB = '2'\nA = '1'\n"
	both := settings(t, FileName, all, "hark.toml", "[claude]\npath = '/old'\n")
	for _, tc := range []struct {
		at   Place
		want Config
	}{
		{Place{}, defaults},
		{Place{Dir: settings(t)}, defaults},
		{Place{Dir: settings(t, FileName, "# path = '/opt/claude'\n")}, defaults},
		{Place{Dir: settings(t, FileName, all)}, set},
		{Place{Dir: both, Seen: []string{FileName, "hark.toml"}, HarkTOML: both + "/hark.toml"}, set},
		// What a server from before claude.toml says.
		{Place{HarkTOML: both + "/hark.toml"}, set},
		// Its hark.toml was deleted, so nothing is left there.
		{Place{Dir: settings(t), Seen: []string{"hark.toml"}, HarkTOML: settings(t) + "/hark.toml"}, defaults},
		{Place{HarkTOML: settings(t, "hark.toml", "[claude]\n[server]\nmodel = 'x'\n") + "/hark.toml"}, defaults},
	} {
		if got, err := Load(tc.at, defaults); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%+v: got %+v, %v; want %+v", tc.at, got, err, tc.want)
		}
	}
	if got, err := Load(Place{}, Config{}); err != nil || got.Path != "claude" {
		t.Errorf("got %+v, %v; want claude, which isn't on PATH", got, err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if got, err := Load(Place{}, Config{}); err != nil || got.Path != filepath.Join(bin, "claude") {
		t.Errorf("got %+v, %v; want the claude on PATH", got, err)
	}
}

func TestSettingsThatWouldBeMissedAreAnError(t *testing.T) {
	linked := settings(t)
	if err := os.Symlink("nowhere", filepath.Join(linked, FileName)); err != nil {
		t.Fatal(err)
	}
	left := settings(t, "hark.toml", "[server]\nmodel = 'a mistake\n[claude]\npath = 'hunter2'\n")
	empty := settings(t, FileName, "", "hark.toml", "claude.path = 'hunter2'\n")
	gone := settings(t)
	for _, tc := range []struct {
		at   Place
		want string
	}{
		{Place{Dir: gone, Seen: []string{FileName}}, gone + "/claude.toml is missing"},
		{Place{Dir: linked}, linked + "/claude.toml is missing"},
		{Place{Dir: left, HarkTOML: left + "/hark.toml"}, "move them to " + left + "/claude.toml"},
		{Place{HarkTOML: left + "/hark.toml"}, "move them to " + left + "/claude.toml"},
		{Place{Dir: empty, Seen: []string{FileName}, HarkTOML: empty + "/hark.toml"}, "move them to " + empty + "/claude.toml"},
	} {
		if _, err := Load(tc.at, Config{}); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: got %v, want %q", tc.at, err, tc.want)
		}
	}
}

func TestAFileThatIsJustBeingSavedIsReadAgain(t *testing.T) {
	for name, dir := range map[string]string{"missing": settings(t), "empty": settings(t, FileName, "")} {
		saved := make(chan error)
		go func() {
			time.Sleep(saving / 4)
			saved <- os.WriteFile(filepath.Join(dir, FileName), []byte("config-dir = '/c'\n"), 0o600)
		}()
		if got, err := Load(Place{Dir: dir, Seen: []string{FileName}}, Config{}); err != nil || got.ConfigDir != "/c" {
			t.Errorf("%s: got %+v, %v", name, got, err)
		}
		if err := <-saved; err != nil {
			t.Fatal(err)
		}
	}
}

func TestAMistakeInTheSettingsIsNamedWithoutItsValue(t *testing.T) {
	for content, want := range map[string]string{
		"path = ' '":                           "path is blank",
		"path = { hunter2 = 'hunter2' }":       "path",
		"config-dir = 'hunter2'":               "config-dir is not an absolute path",
		"idle-timeout = 'hunter2'":             "idle-timeout is a setting of the server: it goes in the [server] table of hark.toml",
		"env = 'hunter2'":                      "env is not a table",
		"env = ['TOKEN=hunter2']":              "env is not a table",
		"env = { 'TOKEN=hunter2' = '' }":       "env: a variable's name",
		"env = { TOKEN = ['hunter2'] }":        "env.TOKEN is not a string",
		"env = { TOKEN = \"hunter2\\u0000\" }": "env.TOKEN is not a string",
		"token = 'hunter2'":                    "unknown keys token",
		"[claude]\npath = 'hunter2'":           "unknown keys claude, claude.path",
		"\nTOKEN = hunter2":                    "line 2 ",
		"\nTOKEN = \"hunter2":                  "line 2 ",
		"\nTOKEN = \"a\" hunter2":              "line 2 ",
		"\nTOKEN = \"\\hunter2\"":              "line 2 ",
		"\nTOKEN = 0xhunter2":                  "line 2 ",
		"\nTOKEN = 5hunter2":                   "line 2 ",
		"\nTOKEN = 'a\nhunter2==":              "line 2 ",
		"\nhunter2==":                          "line 2 ",
		"\nhunter2 hunter2":                    "line 2 ",
		"hunter2 = 1\nhunter2 = 2":             "line 2 ",
		"env = { TOKEN = \"hunter2\"\npath = ": "line ",
		"[env\nTOKEN = \"hunter2\"":            "line ",
		"[hunter2":                             "line ",
	} {
		dir := settings(t, FileName, content+"\n")
		_, err := Load(Place{Dir: dir}, Config{})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), dir+"/claude.toml: ") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
}

func TestAnotherRuntimeIsRefused(t *testing.T) {
	if _, err := open(protocol.Start{Runtime: "other"}, Config{}, slog.New(slog.DiscardHandler)); err == nil || err.Error() != "hark-claude has no runtime other" {
		t.Errorf("got %v", err)
	}
}

func TestTheExampleFileHasEveryClaudeSetting(t *testing.T) {
	asIs, err := Load(Place{Dir: "../doc/examples"}, Config{})
	if err != nil || asIs.ConfigDir != "" || asIs.Env != nil {
		t.Errorf("as it is, it gives %+v, %v; want the defaults", asIs, err)
	}
	got, err := Load(Place{Dir: filepath.Dir(clienttest.ExampleSettings(t, "../doc/examples/"+FileName))}, Config{})
	if err != nil || got.Path != asIs.Path || got.ConfigDir == "" || got.Env == nil {
		t.Errorf("got %+v, %v; want each setting, and the default path", got, err)
	}
}
