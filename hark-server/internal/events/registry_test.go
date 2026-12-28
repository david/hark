package events

import (
	"slices"
	"testing"
)

func TestATypeNameWithoutAVersionMatchesEveryVersion(t *testing.T) {
	for _, names := range [][]string{{"session-created"}, {"session-created.v1"}} {
		got, err := ResolveTypes(names)
		if err != nil || !slices.Equal(got, []string{"session-created.v1"}) {
			t.Errorf("ResolveTypes(%q) = %q, %v", names, got, err)
		}
	}
}

func TestUnknownTypeNamesAreRefused(t *testing.T) {
	for _, name := range []string{"session", "session-created.v9", "session-created."} {
		if _, err := ResolveTypes([]string{name}); err == nil {
			t.Errorf("ResolveTypes(%q) succeeded, want an error", name)
		}
	}
}

func TestClientTypeNamesPassThroughExactly(t *testing.T) {
	got, err := ResolveTypes([]string{"client:note", "session-created", "client:recap"})
	if err != nil || !slices.Equal(got, []string{"client:note", "session-created.v1", "client:recap"}) {
		t.Errorf("got %q, %v", got, err)
	}
	for _, bad := range []string{"client:note.v1", "client:Note", "client:"} {
		if _, err := ResolveTypes([]string{bad}); err == nil {
			t.Errorf("ResolveTypes(%q) succeeded, want an error", bad)
		}
	}
}

func TestNoBuiltInTypeStartsWithTheClientPrefix(t *testing.T) {
	for _, stored := range Registry {
		if IsClientType(stored) {
			t.Errorf("built-in type %s starts with %s", stored, ClientPrefix)
		}
	}
}
