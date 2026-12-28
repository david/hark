package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	DefaultFiles  = []string{"AGENTS.md", "CLAUDE.md"}
	DefaultSkills = []string{".agents/skills", ".claude/skills"}
)

type File struct {
	Path   string `json:"path"`
	Text   string `json:"-"`
	SHA256 string `json:"-"`
}

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	SHA256      string `json:"-"`
}

type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type Loaded struct {
	Files   []File
	Skills  []Skill
	Skipped []Skipped
}

func Resolve(home, cwd string, files, skillDirs []string, ceiling string) Loaded {
	var loaded Loaded
	for _, dir := range directories(home, cwd, ceiling) {
		loaded.instructions(dir, files)
		loaded.skills(dir, skillDirs)
	}
	return loaded
}

func directories(home, cwd, ceiling string) []string {
	if ceiling != "" {
		ceiling = filepath.Clean(ceiling)
	}
	var inward []string
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		inward = append(inward, dir)
		if dir == ceiling || dir == filepath.Dir(dir) {
			break
		}
	}
	slices.Reverse(inward)
	if home == "" {
		return inward
	}
	home = filepath.Clean(home)
	return append([]string{home}, slices.DeleteFunc(inward, func(dir string) bool { return dir == home })...)
}

func (l *Loaded) instructions(dir string, names []string) {
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil && info.IsDir() {
			err = errors.New("it is a directory")
		}
		var text []byte
		if err == nil {
			text, err = ReadRegular(path)
		}
		switch {
		case err != nil:
			l.skip(path, "unreadable: "+err.Error())
		case strings.TrimSpace(string(text)) == "":
			l.skip(path, "the file is blank")
		case !utf8.Valid(text):
			l.skip(path, "the file is not UTF-8 text")
		default:
			l.Files = append(l.Files, File{Path: path, Text: string(text), SHA256: Hash(text)})
		}
		return
	}
}

func (l *Loaded) skills(dir string, names []string) {
	for _, name := range names {
		root := filepath.Join(dir, name)
		entries, err := os.ReadDir(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			l.skip(root, "unreadable: "+err.Error())
			return
		}
		for _, entry := range entries {
			folder := filepath.Join(root, entry.Name())
			path := filepath.Join(folder, "SKILL.md")
			info, err := os.Stat(folder)
			if err != nil {
				if entry.Type()&fs.ModeSymlink != 0 {
					l.skip(folder, "unreadable: "+err.Error())
				}
				continue
			}
			if !info.IsDir() {
				continue
			}
			if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			skill, _, err := ReadSkill(path)
			if err != nil {
				l.skip(path, err.Error())
				continue
			}
			l.Skills = slices.DeleteFunc(l.Skills, func(s Skill) bool { return s.Name == skill.Name })
			l.Skills = append(l.Skills, skill)
		}
		return
	}
}

func (l *Loaded) skip(path, reason string) {
	l.Skipped = append(l.Skipped, Skipped{Path: path, Reason: reason})
}

func ReadSkill(path string) (Skill, string, error) {
	data, err := ReadRegular(path)
	if err != nil {
		return Skill{}, "", errors.New("unreadable: " + err.Error())
	}
	if !utf8.Valid(data) {
		return Skill{}, "", errors.New("the file is not UTF-8 text")
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || lines[0] != "---" {
		return Skill{}, "", errors.New("no frontmatter: the file must start with a --- line")
	}
	end := slices.Index(lines[1:], "---")
	if end < 0 {
		return Skill{}, "", errors.New("the frontmatter has no closing --- line")
	}
	var front struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:1+end], "\n")), &front); err != nil {
		return Skill{}, "", errors.New("invalid frontmatter: " + err.Error())
	}
	name := strings.Join(strings.Fields(front.Name), " ")
	description := strings.Join(strings.Fields(front.Description), " ")
	switch {
	case name == "":
		return Skill{}, "", errors.New("no name in the frontmatter")
	case description == "":
		return Skill{}, "", errors.New("no description in the frontmatter")
	}
	body := strings.TrimLeft(strings.Join(lines[end+2:], "\n"), "\n")
	return Skill{Name: name, Description: description, Path: path, SHA256: Hash(data)}, body, nil
}

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func SystemPrompt(base string, loaded Loaded, system string) string {
	text, _, _ := Render("", base, loaded, Data{})
	return Append(text, system)
}

func Append(text, system string) string {
	if system == "" {
		return text
	}
	return text + "\n\n" + system
}
