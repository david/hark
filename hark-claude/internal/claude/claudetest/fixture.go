package claudetest

import (
	"embed"
	"path"
)

//go:embed testdata/claude/*.jsonl
var fixtures embed.FS

// Fixture returns lines that a real claude wrote, for the fake one's script.
func Fixture(name string) ([]byte, error) {
	return fixtures.ReadFile(path.Join("testdata/claude", name+".jsonl"))
}
