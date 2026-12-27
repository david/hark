package compact

import (
	"reflect"
	"testing"

	"hark/claude"
)

func TestTheSettingsAreWhereTheServerSays(t *testing.T) {
	for _, tc := range []struct {
		limit, dir, files, harkTOML string
		want                        claude.Place
	}{
		{"4096", "/s", "claude.toml:hark.toml", "/s/hark.toml", claude.Place{Dir: "/s", Seen: []string{"claude.toml", "hark.toml"}, HarkTOML: "/s/hark.toml"}},
		{"4096", "/s", "", "", claude.Place{Dir: "/s", Seen: []string{}}},
		// A server from before claude.toml.
		{"4096", "", "", "/s/hark.toml", claude.Place{Seen: []string{}, HarkTOML: "/s/hark.toml"}},
		{"4096", "", "", "", claude.Place{Seen: []string{}}},
	} {
		t.Setenv("HARK_MAX_OUTPUT", tc.limit)
		t.Setenv("HARK_CONFIG_DIR", tc.dir)
		t.Setenv("HARK_CONFIG_FILES", tc.files)
		t.Setenv("HARK_CONFIG", tc.harkTOML)
		if at, limit, err := given(); err != nil || limit != 4096 || !reflect.DeepEqual(at, tc.want) {
			t.Errorf("%+v: got %+v, %d, %v", tc, at, limit, err)
		}
	}
	t.Setenv("HARK_MAX_OUTPUT", "")
	if _, _, err := given(); err == nil {
		t.Error("a server that gives no limit was taken")
	}
}
