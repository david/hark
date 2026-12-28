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
	// The tags are those of the tests that run only when asked for.
	out, err := exec.Command(gocmd, append([]string{"list", "-tags", "local,live"}, args...)...).Output()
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

// The server and every client share it, so it depends on neither, nor on anything else.
func TestTheAPIUsesOnlyTheStandardLibrary(t *testing.T) {
	deps := goList(t, "-deps", "-test", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "hark/api/...")
	for _, dep := range deps {
		if !strings.HasPrefix(dep, "hark/api") && !strings.HasPrefix(dep, "[hark/api") {
			t.Errorf("the API depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/api") {
		t.Errorf("go list didn't list hark/api: %v", deps)
	}
}

// Every client of hark, such as hark tui or a phone app, builds on these packages, so they stay free of the server
// and of any UI.
func TestTheClientPackagesUseOnlyTheAPIAndTheStandardLibrary(t *testing.T) {
	deps := goList(t, "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "hark/client/...")
	for _, dep := range deps {
		if !slices.Contains([]string{"hark/api", "hark/client", "hark/client/conversation", "hark/client/clienttest"}, dep) {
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
		if isHark(path) && path != "hark/api" && path != "hark/client" && path != "hark/client/conversation" {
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

// A policy is built on hark, so it uses only what every client does.
func TestThePoliciesUseOnlyTheClientPackageAndTheAPI(t *testing.T) {
	for _, name := range []string{"hark-titler", "hark-compactor"} {
		imports := goList(t, "-f", `{{join .Imports "\n"}}`, "hark/cmd/"+name)
		for _, path := range imports {
			if isHark(path) && path != "hark/api" && path != "hark/client" {
				t.Errorf("%s imports %s", name, path)
			}
		}
		if !slices.Contains(imports, "hark/client") {
			t.Errorf("go list didn't list %s's imports: %v", name, imports)
		}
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

func TestTheClaudeProgramsUseOnlyTheRunnerKitTheClientAndTheAPI(t *testing.T) {
	deps := goList(t, "-deps", "-test", "-f", "{{.ImportPath}}", "hark/claude/...", "hark/cmd/hark-claude", "hark/cmd/hark-claude-compact")
	for _, dep := range deps {
		allowed := slices.ContainsFunc([]string{"hark/claude", "hark/runner", "hark/client", "hark/api", "hark/cmd/hark-claude", "hark/cmd/hark-claude-compact"}, func(name string) bool {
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

// The programs around the server are to be able to become projects of their own, with their tests. So a test that needs a
// server starts one, with clienttest, rather than linking it, and hark's own tests do without the others' programs.
func TestEachProjectAndItsTestsUseOnlyTheProjectsTheyMay(t *testing.T) {
	const own = "hark itself"
	uses := map[string][]string{
		"hark/api":                nil,
		"hark/client":             {"hark/api"},
		"hark/runner":             nil,
		"hark/claude":             {"hark/api", "hark/client", "hark/runner"},
		"hark/cmd/hark-tui":       {"hark/api", "hark/client"},
		"hark/cmd/hark-titler":    {"hark/api", "hark/client"},
		"hark/cmd/hark-compactor": {"hark/api", "hark/client"},
		"hark/cmd/hark-schedule":  nil,
		"hark/cmd/hark-worktree":  nil,
		"hark/release":            nil,
		own:                       {"hark/api", "hark/client", "hark/runner"},
	}
	projectOf := func(path string) string {
		if path == "hark/cmd/hark-claude" || path == "hark/cmd/hark-claude-compact" {
			return "hark/claude"
		}
		for project := range uses {
			if path == project || strings.HasPrefix(path, project+"/") {
				return project
			}
		}
		return own
	}
	// So that go test doesn't give an earlier result when any of the files has changed: it doesn't see what go list reads.
	// cmd has no package of its own, so go list doesn't name it.
	for _, dir := range append(goList(t, "-f", "{{.Dir}}", "hark/..."), "../../cmd") {
		if _, err := os.ReadDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	packages := map[string][]string{}
	for _, path := range goList(t, "hark/...") {
		packages[projectOf(path)] = append(packages[projectOf(path)], path)
	}
	for project, allowed := range uses {
		if len(packages[project]) == 0 {
			t.Errorf("go list didn't list %s", project)
			continue
		}
		for _, dep := range goList(t, append([]string{"-deps", "-test", "-f", "{{.ImportPath}}"}, packages[project]...)...) {
			// A package built for the tests of another is listed as "a [b.test]".
			dep = strings.TrimSuffix(strings.TrimSuffix(dep, ".test"), "_test")
			if of := projectOf(dep); isHark(dep) && of != project && !slices.Contains(allowed, of) {
				t.Errorf("%s or its tests depend on %s", project, dep)
			}
		}
	}
}

// serverFiles are the server itself, and what it starts. All else in hark's binary is a thin client of it.
var serverFiles = []string{"server_run.go", "runner.go", "mw.go", "exec.go"}

func importsOf(t *testing.T, file string) []string {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, spec := range parsed.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		paths = append(paths, path)
	}
	return paths
}

// The server is to become a program of its own, which has no use for its client. Only its tests do.
func TestTheServerDoesntUseTheClient(t *testing.T) {
	packages := []string{"-deps"}
	for _, file := range serverFiles {
		for _, path := range importsOf(t, file) {
			if isHark(path) {
				packages = append(packages, path)
			}
		}
	}
	deps := goList(t, packages...)
	for _, dep := range deps {
		if dep == "hark/client" || strings.HasPrefix(dep, "hark/client/") {
			t.Errorf("the server depends on %s", dep)
		}
	}
	if !slices.Contains(deps, "hark/server") || !slices.Contains(deps, "hark/api") {
		t.Errorf("go list didn't list the server's packages: %v", deps)
	}
}

func TestTheCommandsUseOnlyTheClientTheAPIAndEvents(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || slices.Contains(serverFiles, file) {
			continue
		}
		for _, path := range importsOf(t, file) {
			found = found || path == "hark/client"
			if isHark(path) && path != "hark/api" && path != "hark/client" && path != "hark/events" {
				t.Errorf("%s imports %s", file, path)
			}
		}
	}
	if !found {
		t.Error("no command imports hark/client")
	}
}
