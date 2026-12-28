package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// go.mod names hark-client, but for the tests alone: the server has no use for its own client.
func TestTheServerDoesntUseTheClient(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "github.com/david/hark/hark-api") {
		t.Errorf("go list didn't list hark-api: %v", deps)
	}
	for _, dep := range deps {
		if strings.HasPrefix(dep, "github.com/david/hark/hark-client") {
			t.Errorf("hark-server depends on %s", dep)
		}
	}
}

// Claude Code is one runtime of several, in programs of its own.
func TestTheServerKnowsNothingOfClaude(t *testing.T) {
	read := 0
	for _, dir := range []string{"server", "loop", "config"} {
		files, err := filepath.Glob("../../internal/" + dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			read++
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				if strings.Contains(strings.ToLower(line), "claude") {
					t.Errorf("%s:%d mentions Claude: %s", file, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
	if read < 10 {
		t.Errorf("only %d files were read", read)
	}
}
