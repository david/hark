package main

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func goList(t *testing.T, args ...string) []string {
	t.Helper()
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH")
	}
	out, err := exec.Command(gocmd, append([]string{"list"}, args...)...).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", strings.Join(args, " "), err)
	}
	return strings.Fields(string(out))
}

func isHark(path string) bool {
	return path == "hark" || strings.HasPrefix(path, "hark/")
}

// hark starts on every agent command, so it must not link the TUI and markdown libraries hark tui uses.
func TestHarkDoesNotLinkTheTUILibraries(t *testing.T) {
	deps := goList(t, "-deps", ".")
	for _, dep := range deps {
		if strings.HasPrefix(dep, "charm.land/") || strings.HasPrefix(dep, "github.com/charmbracelet/") || strings.HasPrefix(dep, "github.com/yuin/goldmark") {
			t.Errorf("hark depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/client") {
		t.Errorf("go list -deps didn't list hark/client: %v", deps)
	}
}

// Every client of hark, such as hark tui or a phone app, builds on these packages, so they stay free of the server
// and of any UI.
func TestTheClientPackagesUseOnlyTheStandardLibrary(t *testing.T) {
	deps := goList(t, "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "hark/client/...")
	for _, dep := range deps {
		if dep != "hark/client" && dep != "hark/client/conversation" {
			t.Errorf("the client packages depend on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/client/conversation") {
		t.Errorf("go list didn't list hark/client/conversation: %v", deps)
	}
}

// A runner may be a program of another repository, which builds on these packages without the rest of hark. Their tests
// have to be able to go with them.
func TestTheRunnerKitUsesOnlyTheStandardLibrary(t *testing.T) {
	deps := goList(t, "-deps", "-test", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "hark/runner/...")
	for _, dep := range deps {
		if dep != "hark/runner" && !strings.HasPrefix(dep, "hark/runner/") && !strings.HasPrefix(dep, "hark/runner.") && !strings.HasPrefix(dep, "[hark/runner") {
			t.Errorf("the runner kit depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/runner/bash") {
		t.Errorf("go list didn't list hark/runner/bash: %v", deps)
	}
}

func TestTheRunnerProtocolUsesOnlyTheStandardLibrary(t *testing.T) {
	deps := goList(t, "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "hark/runner/protocol/...")
	for _, dep := range deps {
		if dep != "hark/runner/protocol" && dep != "hark/runner/protocol/conversations" {
			t.Errorf("the runner protocol depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/runner/protocol") {
		t.Errorf("go list didn't list hark/runner/protocol: %v", deps)
	}
}

func TestHarkAttachUsesOnlyTheClientPackages(t *testing.T) {
	imports := goList(t, "-f", `{{join .Imports "\n"}}`, "hark/cmd/hark-tui")
	for _, path := range imports {
		if isHark(path) && path != "hark/client" && path != "hark/client/conversation" {
			t.Errorf("hark-tui imports %s", path)
		}
	}
	if !slices.Contains(imports, "hark/client") {
		t.Errorf("go list didn't list hark-tui's imports: %v", imports)
	}
}

func TestHarkWorktreeUsesNothingFromHark(t *testing.T) {
	deps := goList(t, "-deps", "-test", "-f", "{{.ImportPath}}", "hark/cmd/hark-worktree")
	for _, dep := range deps {
		if isHark(dep) && !strings.HasPrefix(dep, "hark/cmd/hark-worktree") {
			t.Errorf("hark-worktree depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/cmd/hark-worktree") {
		t.Errorf("go list didn't list hark-worktree: %v", deps)
	}
}

func TestHarkScheduleUsesNothingFromHark(t *testing.T) {
	deps := goList(t, "-deps", "-test", "-f", "{{.ImportPath}}", "hark/cmd/hark-schedule")
	for _, dep := range deps {
		if isHark(dep) && !strings.HasPrefix(dep, "hark/cmd/hark-schedule") {
			t.Errorf("hark-schedule depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/cmd/hark-schedule") {
		t.Errorf("go list didn't list hark-schedule: %v", deps)
	}
}

// A policy is built on hark, so it uses only what every client does, and its own table of hark.toml.
func TestThePoliciesUseOnlyTheClientAndSettingsPackages(t *testing.T) {
	for _, name := range []string{"hark-titler", "hark-compactor"} {
		imports := goList(t, "-f", `{{join .Imports "\n"}}`, "hark/cmd/"+name)
		for _, path := range imports {
			if isHark(path) && path != "hark/client" && path != "hark/settings" {
				t.Errorf("%s imports %s", name, path)
			}
		}
		if !slices.Contains(imports, "hark/client") {
			t.Errorf("go list didn't list %s's imports: %v", name, imports)
		}
	}
}

// The policies link this package, so it must not bring the server's code into them.
func TestTheSettingsPackageUsesNothingFromHark(t *testing.T) {
	deps := goList(t, "-deps", "hark/settings")
	for _, dep := range deps {
		if isHark(dep) && dep != "hark/settings" {
			t.Errorf("hark/settings depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/settings") {
		t.Errorf("go list didn't list hark/settings: %v", deps)
	}
}

// Claude Code is one runtime of several, in programs of its own, which are to be able to leave this repository.
func TestTheServerKnowsNothingOfClaude(t *testing.T) {
	deps := goList(t, "-deps", ".")
	for _, dep := range deps {
		if dep == "hark/claude" || strings.HasPrefix(dep, "hark/claude/") {
			t.Errorf("hark depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/server") {
		t.Errorf("go list didn't list hark/server: %v", deps)
	}
	read := 0
	for _, dir := range []string{"server", "loop", "config"} {
		files, err := filepath.Glob("../../" + dir + "/*.go")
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

func TestTheClaudeProgramsUseOnlyTheRunnerKitTheClientAndSettings(t *testing.T) {
	deps := goList(t, "-deps", "-test", "-f", "{{.ImportPath}}", "hark/claude/...", "hark/cmd/hark-claude", "hark/cmd/hark-claude-compact")
	for _, dep := range deps {
		allowed := slices.ContainsFunc([]string{"hark/claude", "hark/runner", "hark/client", "hark/settings", "hark/cmd/hark-claude", "hark/cmd/hark-claude-compact"}, func(name string) bool {
			return dep == name || strings.HasPrefix(dep, name+"/") || strings.HasPrefix(dep, name+".") || strings.HasPrefix(dep, name+"_test")
		})
		if isHark(dep) && !allowed {
			t.Errorf("the claude programs depend on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/claude/compact") || !slices.Contains(deps, "hark/cmd/hark-claude") {
		t.Errorf("go list didn't list the claude programs: %v", deps)
	}
}

// The server is in hark's binary, but a command is a thin client of it. The files below are what the server starts, and
// the server itself.
func TestTheCommandsUseOnlyTheClientAndEvents(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || slices.Contains([]string{"server_run.go", "runner.go", "mw.go", "exec.go"}, file) {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			found = found || path == "hark/client"
			if isHark(path) && path != "hark/client" && path != "hark/events" {
				t.Errorf("%s imports %s", file, path)
			}
		}
	}
	if !found {
		t.Error("no command imports hark/client")
	}
}
