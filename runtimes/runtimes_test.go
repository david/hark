package runtimes

import (
	"log/slog"
	"testing"

	"hark/runner/protocol"
)

func TestARuntimeThatCantBeOpenedSaysWhyWithoutItsSecrets(t *testing.T) {
	for _, tc := range []struct{ runtime, settings, want string }{
		{"other", `{}`, "hark has no runtime other"},
		{"claude-code", `{"env":"hidden"}`, "the claude-code runtime's settings can't be read at /env"},
	} {
		_, err := Open(protocol.Start{Runtime: tc.runtime, Settings: []byte(tc.settings)}, slog.New(slog.DiscardHandler))
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v, want %q", tc.runtime, err, tc.want)
		}
	}
}
