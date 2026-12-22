package events

import "testing"

func TestEveryLevelParsesAndOthersAreRefused(t *testing.T) {
	for _, level := range []string{"default", "low", "medium", "high", "xhigh", "max"} {
		if _, err := ParseEffort(level); err != nil {
			t.Errorf("ParseEffort(%q): %v", level, err)
		}
	}
	for _, raw := range []string{"", "turbo", "Low", " low", "none"} {
		if _, err := ParseEffort(raw); err == nil {
			t.Errorf("ParseEffort(%q) succeeded, want an error", raw)
		}
	}
}
