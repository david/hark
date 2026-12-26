package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each program reads the whole file, also what may be secret in another's table, and its errors end up in logs.
func TestAFileThatIsNotTOMLIsRefusedWithoutWhatItSays(t *testing.T) {
	for content, line := range map[string]string{
		"[claude.env]\nTOKEN = hunter2\n":                "line 2 ",
		"[claude.env]\nTOKEN = \"hunter2\n":              "line 2 ",
		"[claude.env]\nTOKEN = \"a\" hunter2\n":          "line 2 ",
		"[claude.env]\nTOKEN = \"\\hunter2\"\n":          "line 2 ",
		"[claude.env]\nTOKEN = 0xhunter2\n":              "line 2 ",
		"[claude.env]\nTOKEN = 5hunter2\n":               "line 2 ",
		"[claude.env]\nTOKEN = 'a\nhunter2==\n":          "line 2 ",
		"[claude.env]\nhunter2==\n":                      "line 2 ",
		"[claude.env]\nhunter2 hunter2\n":                "line 2 ",
		"[claude.env]\nhunter2 = 1\nhunter2 = 2\n":       "line 3 ",
		"[claude]\nenv = { TOKEN = \"hunter2\"\npath = ": "line ",
		"[claude.env\nTOKEN = \"hunter2\"\n":             "line ",
		"[hunter2":                                       "line 1 ",
	} {
		path := filepath.Join(t.TempDir(), "hark.toml")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(path, true); err == nil || strings.Contains(err.Error(), "hunter2") || !strings.HasPrefix(err.Error(), path+": toml: "+line) {
			t.Errorf("%q: got %v", content, err)
		}
	}
}
