package clienttest

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"testing"
)

var commentedSetting = regexp.MustCompile(`(?m)^#([a-z-]+ = )`)

// ExampleSettings returns a copy of an example settings file with every setting uncommented.
func ExampleSettings(t testing.TB, example string) string {
	t.Helper()
	data, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), filepath.Base(example))
	if err := os.WriteFile(path, commentedSetting.ReplaceAll(data, []byte("$1")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// WantKeys checks that what a settings file, or a table of it, was decoded to has exactly the keys in the toml tags of
// settings.
func WantKeys(t testing.TB, where string, keys map[string]any, settings any) {
	t.Helper()
	var want []string
	for _, field := range reflect.VisibleFields(reflect.TypeOf(settings)) {
		if key := field.Tag.Get("toml"); key != "" {
			want = append(want, key)
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, want) {
		t.Errorf("%s has %q, want %q", where, got, want)
	}
}
