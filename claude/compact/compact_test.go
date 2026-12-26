package compact

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheFileAndTheOutputLimitAreTheServersAlsoOfAnOlderOne(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "hark.toml")
	file := filepath.Join(t.TempDir(), "hark.toml")
	if err := os.WriteFile(file, []byte("[bash]\nmiddleware = [{ sh = 'x' }]\nmax-output = \"40KiB\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		limit, config, file string
		want                int64
	}{
		{"4096", file, file, 4096},
		{"4096", missing, missing, 4096},
		{"4096", "", "", 4096},
		{"", file, file, 40 << 10},
		{"", missing, "", 30 << 10},
	} {
		t.Setenv("HARK_MAX_OUTPUT", tc.limit)
		t.Setenv("HARK_CONFIG", tc.config)
		if file, got, err := given(); err != nil || got != tc.want || file != tc.file {
			t.Errorf("%+v: got %q, %d, %v", tc, file, got, err)
		}
	}
	t.Setenv("HARK_CONFIG", "")
	if _, _, err := given(); err == nil {
		t.Error("a server that gives neither was taken")
	}
}
