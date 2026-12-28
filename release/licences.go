package main

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed Apache-2.0.txt
var apache []byte

var (
	legalRe   = regexp.MustCompile(`(?i)^(licen[cs]e|unlicen[cs]e|copying|copyright|notice|patents|authors)`)
	licenceRe = regexp.MustCompile(`(?i)^(licen[cs]e|unlicen[cs]e|copying)`)
)

type goPackage struct {
	Dir      string
	Standard bool
	Module   *struct {
		Path, Version, Dir string
		Main               bool
	}
}

// licences collects the legal files of every module compiled into the binaries, and Go's own for its standard
// library: those at the module's root and beside or above each package that is compiled in.
func licences(root, arch string) ([]file, error) {
	projects, err := programs(root)
	if err != nil {
		return nil, err
	}
	var list strings.Builder
	for _, project := range projects {
		packages, err := goOutput(project, target(arch), "list", "-deps", "-json=Dir,Standard,Module", "./cmd/...")
		if err != nil {
			return nil, err
		}
		list.WriteString(packages)
	}
	env, err := goOutput(".", target(arch), "env", "GOROOT", "GOVERSION")
	if err != nil {
		return nil, err
	}
	goroot, goversion, _ := strings.Cut(strings.TrimSpace(env), "\n")

	var files []file
	licensed := map[string]bool{}
	seen := map[string]bool{}
	packages := jsontext.NewDecoder(strings.NewReader(list.String()))
	for {
		var p goPackage
		if err := json.UnmarshalDecode(packages, &p, json.RejectUnknownMembers(false)); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		var module, dir string
		switch {
		case p.Standard:
			module, dir = "go@"+strings.TrimPrefix(goversion, "go"), goroot
		case p.Module == nil:
			return nil, fmt.Errorf("package in %s has no module", p.Dir)
		case p.Module.Main || strings.HasPrefix(p.Module.Path, "github.com/david/hark/"):
			continue
		default:
			module, dir = p.Module.Path+"@"+p.Module.Version, p.Module.Dir
		}
		if _, ok := licensed[module]; !ok {
			licensed[module] = false
		}
		rel, err := filepath.Rel(dir, p.Dir)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("package directory %s is not in its module's, %s", p.Dir, dir)
		}
		for ; ; rel = filepath.Dir(rel) {
			if key := module + "/" + rel; !seen[key] {
				seen[key] = true
				found, err := legalFiles(filepath.Join(dir, rel))
				if err != nil {
					return nil, err
				}
				for _, f := range found {
					licensed[module] = licensed[module] || rel == "." && licenceRe.MatchString(f.name)
					files = append(files, file{filepath.Join(module, rel, f.name), f.mode, f.data})
				}
			}
			if rel == "." {
				break
			}
		}
	}
	for module, ok := range licensed {
		if !ok {
			return nil, fmt.Errorf("%s is compiled in but has no licence file", module)
		}
	}
	return files, nil
}

// legalFiles adds the Apache licence's text beside a file that only links to it, as its terms ask for a copy.
func legalFiles(dir string) ([]file, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []file
	links, text := false, false
	for _, entry := range entries {
		if entry.IsDir() || !legalRe.MatchString(entry.Name()) || filepath.Ext(entry.Name()) == ".go" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		links = links || bytes.Contains(data, []byte("apache.org/licenses/LICENSE-2.0"))
		text = text || bytes.Contains(data, []byte("TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION"))
		files = append(files, file{entry.Name(), 0o644, data})
	}
	if links && !text {
		files = append(files, file{"Apache-2.0.txt", 0o644, apache})
	}
	return files, nil
}
