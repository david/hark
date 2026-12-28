package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"
	"go.yaml.in/yaml/v3"
)

func TestMain(m *testing.M) {
	// Built with -race, a program sleeps a second as it exits, so the tests that run one would take longer.
	if _, set := os.LookupEnv("GORACE"); !set {
		os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
	os.Exit(m.Run())
}

// tools are the only real programs the installer finds in a test: never the machine's own systemctl or hark.
var tools = strings.Fields("bash cat chmod cp cut dirname env find flock grep gzip id ln mkdir mktemp mv readlink rm sed sleep sh sha256sum stat tar timeout uname")

// readsOtherProjects is for a test that does: go test doesn't see that their files have changed, but it does see this,
// their sum.
func readsOtherProjects() { os.Getenv("HARK_TEST_FILES") }

func TestInstall(t *testing.T) {
	readsOtherProjects()
	testscript.Run(t, testscript.Params{
		Condition: func(cond string) (bool, error) {
			if cond == "root" {
				return os.Geteuid() == 0, nil
			}
			return false, fmt.Errorf("unknown condition %q", cond)
		},
		Dir:                 "testdata/script",
		RequireExplicitExec: true,
		RequireUniqueNames:  true,
		Setup: func(env *testscript.Env) error {
			bin := filepath.Join(env.WorkDir, "tools")
			home := filepath.Join(env.WorkDir, "home")
			if err := errors.Join(os.Mkdir(bin, 0o755), os.Mkdir(home, 0o755), os.Mkdir(filepath.Join(env.WorkDir, "systemd"), 0o755)); err != nil {
				return err
			}
			for _, tool := range tools {
				path, err := exec.LookPath(tool)
				if err != nil {
					return err
				}
				if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
					return err
				}
			}
			for _, fake := range []string{"systemctl", "mv"} {
				data, err := os.ReadFile("testdata/fake-" + fake)
				if err != nil {
					return err
				}
				if err := os.MkdirAll(filepath.Join(env.WorkDir, "fakes"), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(filepath.Join(env.WorkDir, "fakes", fake), data, 0o755); err != nil {
					return err
				}
			}
			env.Setenv("HOME", home)
			env.Setenv("XDG_RUNTIME_DIR", "/run/test")
			env.Setenv("PATH", filepath.Join(env.WorkDir, "fakes")+":"+bin+":"+home+"/.local/bin")
			env.Setenv("MACHINE", runtime.GOARCH)
			return nil
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){"release": releaseCmd, "snapshot": snapshotCmd},
	})
}

// stub is a program that prints its version. As hark server version it prints $WORK/running, for this machine's server.
const stub = `#!/bin/sh
if [ "$1" = server ]; then
  [ "$HARK_SERVER" = /run/test/hark.sock ] && cat "${HOME%%/home}/running"
  exit
fi
echo '{"version":"%s","commit":"0123abc"}'
`

// releaseCmd unpacks a release whose programs are stubs into a directory named after it.
func releaseCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 1 || len(args) > 2 {
		ts.Fatalf("usage: release VERSION [ARCH]")
	}
	r := release{version: args[0], commit: "0123abc", arch: runtime.GOARCH, time: time.Unix(1, 0)}
	if len(args) == 2 {
		r.arch = args[1]
	}
	commands, err := filepath.Glob("../*/cmd/*")
	ts.Check(err)
	var binaries []file
	for _, c := range commands {
		binaries = append(binaries, file{filepath.Base(c), 0o755, fmt.Appendf(nil, stub, r.version)})
	}
	files, err := contents("..", r, binaries, nil)
	ts.Check(err)
	archive := ts.MkAbs(r.version + ".tar.gz")
	_, _, err = pack(archive, r.version, files, r.time)
	ts.Check(err)
	ts.Check(ts.Exec("tar", "xzf", archive, "-C", ts.MkAbs(".")))
}

// snapshotCmd lists every path in a directory with its type, size and modification time.
func snapshotCmd(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 2 {
		ts.Fatalf("usage: snapshot DIR FILE")
	}
	var b strings.Builder
	ts.Check(filepath.WalkDir(ts.MkAbs(args[0]), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(&b, path, info.Mode(), info.Size(), info.ModTime().UnixNano())
		return nil
	}))
	ts.Check(os.WriteFile(ts.MkAbs(args[1]), []byte(b.String()), 0o644))
}

func TestLicencesOfWhatIsCompiledIn(t *testing.T) {
	readsOtherProjects()
	for _, arch := range architectures {
		files, err := licences("..", arch)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, f := range files {
			module, rest, _ := strings.Cut(f.name, "@")
			_, name, _ := strings.Cut(rest, "/")
			names = append(names, module+" "+name)
		}
		for _, want := range []string{
			"go LICENSE",
			"go.yaml.in/yaml/v3 LICENSE", "go.yaml.in/yaml/v3 NOTICE", "go.yaml.in/yaml/v3 Apache-2.0.txt",
			"modernc.org/sqlite LICENSE", "modernc.org/sqlite LICENSE-3RD-PARTY.md",
			"modernc.org/libc LICENSE-3RD-PARTY.md",
			"modernc.org/memory LICENSE-GO", "modernc.org/memory LICENSE-MMAP-GO",
		} {
			if !slices.Contains(names, want) {
				t.Errorf("%s: no %s", arch, want)
			}
		}
		for _, name := range names {
			if strings.HasPrefix(name, "github.com/rogpeppe/") {
				t.Errorf("%s: %s is only used by tests", arch, name)
			}
		}
	}
}

// The maintainer's tag may be on any commit, but only main is reviewed.
func TestTheWorkflowRefusesATagThatIsNotOnMain(t *testing.T) {
	readsOtherProjects()
	data, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct{ Name, Run string }
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	var check string
	for _, step := range workflow.Jobs["build"].Steps {
		if step.Name == "The tag is on main" {
			check = step.Run
		}
	}
	if check == "" {
		t.Fatal("the build job has no such step")
	}
	dir := t.TempDir()
	sh := func(script string) error {
		cmd := exec.Command("bash", "-ec", script)
		cmd.Dir = dir
		// Git sets GIT_DIR for its hooks and for rebase --exec, and with it this script would write to hark's own repository.
		env := slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "GIT_") })
		cmd.Env = append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
		out, err := cmd.CombinedOutput()
		t.Logf("%s\n%s", script, out)
		return err
	}
	if err := sh("git init -q; git commit -q --allow-empty -m one; git tag v1.0.0; git commit -q --allow-empty -m two; git update-ref refs/remotes/origin/main HEAD; git commit -q --allow-empty -m branch; git tag v1.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(sh("git checkout -q v1.0.0"), sh(check)); err != nil {
		t.Errorf("a tag on main was refused: %v", err)
	}
	if err := sh("git checkout -q v1.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := sh(check); err == nil {
		t.Error("a tag that isn't on main was accepted")
	}
}

func TestAnyUncommittedChangeShowsInTheVersion(t *testing.T) {
	readsOtherProjects()
	// As in the test above, for the git that ./build, go build and versionOf run.
	for _, entry := range os.Environ() {
		if name, value, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, value)
			os.Unsetenv(name)
		}
	}
	script, err := os.ReadFile("../build")
	if err != nil {
		t.Fatal(err)
	}
	dir, out := t.TempDir(), t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %q: %v\n%s", name, args, err, output)
		}
		return string(output)
	}
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o755)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		run("./build", out)
		if got := run(filepath.Join(out, "x")); got != want {
			t.Errorf("./build gives version %q, want %q", got, want)
		}
		if got, err := versionOf(dir, ""); got != want || err != nil {
			t.Errorf("a trial release has version %q, %v; want %q", got, err, want)
		}
		if _, err := versionOf(dir, "v1.0.1"); (err != nil) != strings.HasSuffix(want, "-dirty") {
			t.Errorf("a release of %s gives error %v", want, err)
		}
	}
	write("build", string(script))
	write("x/go.mod", "module example.com/x\n\ngo 1.27\n")
	write("x/cmd/x/main.go", "package main\n\nvar version string\n\nfunc main() { print(version) }\n")
	run("git", "init", "-q")
	run("git", "add", "-A")
	run("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "one")
	run("git", "-c", "tag.gpgsign=false", "tag", "v1.0.0")
	check("v1.0.0")
	write("x/cmd/x/new.go", "package main\n")
	check("v1.0.0-dirty")
	run("git", "clean", "-qf", "x")
	write("x/cmd/x/main.go", "package main\n\nvar version string\n\nfunc main() { print(version + \"\") }\n")
	check("v1.0.0-dirty")
}

func TestAModuleWithoutALicenceStopsTheBuild(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"x/go.mod":        "module example.com/x\n\ngo 1.27\n\nrequire example.com/bare v1.0.0\n\nreplace example.com/bare => ../bare\n",
		"x/cmd/x/main.go": "package main\n\nimport _ \"example.com/bare\"\n\nfunc main() {}\n",
		"bare/go.mod":     "module example.com/bare\n",
		"bare/bare.go":    "package bare\n",
		"bare/NOTICE":     "not a licence\n",
	} {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := licences(dir, "amd64")
	if err == nil || err.Error() != "example.com/bare@v1.0.0 is compiled in but has no licence file" {
		t.Errorf("got error %v", err)
	}
}

// An update replaces the units, so a setting in one would be lost: settings go in hark.toml.
func TestTheExampleUnitsHoldNoSettings(t *testing.T) {
	readsOtherProjects()
	for name, command := range map[string]string{"hark": "hark-server run", "hark-compactor": "hark-compactor", "hark-titler": "hark-titler"} {
		data, err := os.ReadFile("../" + strings.Fields(command)[0] + "/examples/" + name + ".service")
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Split(string(data), "\n"); !slices.Contains(lines, "ExecStart=%h/.local/bin/"+command) {
			t.Errorf("%s.service doesn't run just %q", name, command)
		}
	}
}
