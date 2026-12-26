package scripted

import (
	"log/slog"
	"testing"

	"hark/runner/protocol"
)

func TestHarkItselfHasOnlyTheScriptedRuntime(t *testing.T) {
	if _, err := Open(protocol.Start{Runtime: "other"}, slog.New(slog.DiscardHandler)); err == nil || err.Error() != "hark has no runtime other" {
		t.Errorf("got %v", err)
	}
}
