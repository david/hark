// Command release builds hark's release archives: go run -C release . at the top of the repository.
package main

import (
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const usage = `Usage: go run -C release . [--version vX.Y.Z] [--out DIR]

Build the release archives, hark-linux-amd64.tar.gz and hark-linux-arm64.tar.gz,
and their SHA256SUMS in DIR (default ../dist). --version is the release's tag; it
needs a checkout with no uncommitted changes. Without it the archives are a
trial, with the version that git describe gives the checkout.
`

var architectures = []string{"amd64", "arm64"}

var tagRe = regexp.MustCompile(`^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?$`)

func main() {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	version := fs.String("version", "", "")
	out := fs.String("out", "../dist", "")
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		os.Exit(2)
	}
	if fs.NArg() > 0 || *version != "" && !tagRe.MatchString(*version) {
		fmt.Fprintf(os.Stderr, "error: want a --version like v1.2.3 and no arguments\n\n%s", usage)
		os.Exit(2)
	}
	if err := run(*version, *out); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(version, out string) error {
	root, err := goOutput(".", nil, "list", "-m", "-f", "{{.Dir}}")
	if err != nil {
		return err
	}
	root = filepath.Dir(strings.TrimSpace(root))
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	version, err = versionOf(root, version)
	if err != nil {
		return err
	}
	var sums strings.Builder
	for _, arch := range architectures {
		name := "hark-linux-" + arch
		r, binaries, err := build(root, version, arch)
		if err != nil {
			return err
		}
		licences, err := licences(root, arch)
		if err != nil {
			return err
		}
		files, err := contents(root, r, binaries, licences)
		if err != nil {
			return err
		}
		archive := filepath.Join(out, name+".tar.gz")
		sum, size, err := pack(archive, name, files, r.time)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%s  %s.tar.gz\n", sum, name)
		fmt.Printf("%s: hark %s, commit %s, %d files, %.1f MB\n", archive, r.version, r.commit, len(files), float64(size)/1e6)
	}
	return os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(sums.String()), 0o644)
}

// versionOf is the tag, if there is one, and otherwise what ./build gives the checkout.
func versionOf(root, tag string) (string, error) {
	status, err := exec.Command("git", "-C", root, "status", "--porcelain").Output()
	if err != nil {
		return "", fmt.Errorf("git status: %w", err)
	}
	dirty := len(status) > 0
	if tag != "" {
		if dirty {
			return "", errors.New("the checkout has uncommitted changes, so this can't be release " + tag)
		}
		return tag, nil
	}
	described, err := exec.Command("git", "-C", root, "describe", "--tags", "--match", "v*", "--always").Output()
	if err != nil {
		return "", fmt.Errorf("git describe: %w", err)
	}
	version := strings.TrimSpace(string(described))
	if dirty {
		version += "-dirty"
	}
	return version, nil
}

type release struct {
	version, commit, arch string
	time                  time.Time
}

func build(root, version, arch string) (release, []file, error) {
	dir, err := os.MkdirTemp("", "hark-release-")
	if err != nil {
		return release{}, nil, err
	}
	defer os.RemoveAll(dir)
	projects, err := programs(root)
	if err != nil {
		return release{}, nil, err
	}
	for _, project := range projects {
		if _, err := goOutput(project, target(arch), "build", "-trimpath", "-buildvcs=true", "-ldflags", "-s -w -X main.version="+version, "-o", dir+"/", "./cmd/..."); err != nil {
			return release{}, nil, err
		}
	}
	r, err := describe(filepath.Join(dir, "hark"), version, arch)
	if err != nil {
		return release{}, nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return release{}, nil, err
	}
	var binaries []file
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return release{}, nil, err
		}
		binaries = append(binaries, file{entry.Name(), 0o755, data})
	}
	return r, binaries, nil
}

// describe reads the commit from the binary, so the archive can't name another one than it was built from.
func describe(hark, version, arch string) (release, error) {
	info, err := buildinfo.ReadFile(hark)
	if err != nil {
		return release{}, err
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	r := release{version: version, commit: settings["vcs.revision"], arch: arch}
	r.time, err = time.Parse(time.RFC3339, settings["vcs.time"])
	return r, err
}

// programs are the directories of the projects that have programs to release.
func programs(root string) ([]string, error) {
	found, err := filepath.Glob(filepath.Join(root, "*", "cmd"))
	for i := range found {
		found[i] = filepath.Dir(found[i])
	}
	return found, err
}

// target fixes everything in the environment that would change what is built.
func target(arch string) []string {
	return []string{"GOOS=linux", "GOARCH=" + arch, "CGO_ENABLED=0", "GOAMD64=v1", "GOARM64=v8.0", "GOFLAGS=-mod=readonly", "GOWORK=off"}
}

func goOutput(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

func contents(root string, r release, binaries, licences []file) ([]file, error) {
	files := []file{{"RELEASE", 0o644, fmt.Appendf(nil, "version=%s\ncommit=%s\narch=%s\n", r.version, r.commit, r.arch)}}
	for _, b := range binaries {
		files = append(files, file{"bin/" + b.name, b.mode, b.data})
	}
	for _, l := range licences {
		files = append(files, file{"licenses/" + l.name, l.mode, l.data})
	}
	add := func(name, source string, mode int64) error {
		data, err := os.ReadFile(filepath.Join(root, source))
		if err != nil {
			return err
		}
		files = append(files, file{name, mode, data})
		return nil
	}
	if err := errors.Join(add("install.sh", "release/install.sh", 0o755), add("LICENSE", "LICENSE", 0o644)); err != nil {
		return nil, err
	}
	if err := add("INSTALL.md", "INSTALL.md", 0o644); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	examples, err := filepath.Glob(filepath.Join(root, "*", "examples", "*"))
	if err != nil {
		return nil, err
	}
	for _, example := range examples {
		source, err := filepath.Rel(root, example)
		if err != nil {
			return nil, err
		}
		if err := add("doc/examples/"+filepath.Base(example), source, 0o644); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.name, b.name) })
	return files, nil
}
