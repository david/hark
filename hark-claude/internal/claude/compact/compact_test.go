package compact

import (
	"reflect"
	"testing"

	"github.com/david/hark/hark-claude/internal/claude"
)

func TestTheSettingsAreWhereTheServerSays(t *testing.T) {
	for _, tc := range []struct {
		limit, dir, files string
		want              claude.Place
	}{
		{"4096", "/s", "claude.toml:hark.toml", claude.Place{Dir: "/s", Seen: []string{"claude.toml", "hark.toml"}}},
		{"4096", "/s", "", claude.Place{Dir: "/s", Seen: []string{}}},
		{"4096", "", "", claude.Place{Seen: []string{}}},
	} {
		t.Setenv("HARK_MAX_OUTPUT", tc.limit)
		t.Setenv("HARK_CONFIG_DIR", tc.dir)
		t.Setenv("HARK_CONFIG_FILES", tc.files)
		if at, limit, err := given(); err != nil || limit != 4096 || !reflect.DeepEqual(at, tc.want) {
			t.Errorf("%+v: got %+v, %d, %v", tc, at, limit, err)
		}
	}
	t.Setenv("HARK_MAX_OUTPUT", "")
	if _, _, err := given(); err == nil {
		t.Error("a server that gives no limit was taken")
	}
}
