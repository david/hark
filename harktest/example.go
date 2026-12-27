package harktest

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"testing"

	"github.com/BurntSushi/toml"
)

var commentedSetting = regexp.MustCompile(`(?m)^#([a-z-]+ = )`)

// ExampleSettings returns a copy of the example settings file name, in doc/examples, with every setting uncommented.
func ExampleSettings(t *testing.T, name string) string {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(self), "../doc/examples", name))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, commentedSetting.ReplaceAll(data, []byte("$1")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// WantTableKeys checks that the file's table has exactly the keys in the toml tags of settings.
func WantTableKeys(t *testing.T, path, table string, settings any) {
	t.Helper()
	var tables map[string]map[string]any
	if _, err := toml.DecodeFile(path, &tables); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, field := range reflect.VisibleFields(reflect.TypeOf(settings)) {
		if key := field.Tag.Get("toml"); key != "" {
			want = append(want, key)
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(tables[table])); !slices.Equal(got, want) {
		t.Errorf("[%s] has %q, want %q", table, got, want)
	}
}
