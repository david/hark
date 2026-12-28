package prompt

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"text/template"
)

// Data is what a template can read. Every field is fixed when the session is created, so a rendered prompt never
// needs to change afterwards.
type Data struct {
	TopLevel bool
	Runtime  string
	Model    string
	Effort   string
	Cwd      string
}

var blockNames = []string{"intro", "cli", "commands", "subagents", "child"}

var blockHeadings = map[string]string{"# hark": "cli", "## Commands": "commands", "## Subagents": "subagents", "## Your spawner": "child"}

// blockTexts splits the base prompt into its blocks by their headings, each keeping its heading; a block the base
// lacks is empty. A base that doesn't split (a test's) is one literal block.
func blockTexts(base string) map[string]string {
	parts := strings.Split(base, "\n\n#")
	texts := map[string]string{"intro": parts[0]}
	for _, part := range parts[1:] {
		part = "#" + part
		heading, _, _ := strings.Cut(part, "\n")
		name, ok := blockHeadings[heading]
		if !ok {
			return nil
		}
		texts[name] = part
	}
	if len(texts) == 1 {
		return nil
	}
	return texts
}

const builtins = `{{define "instructions"}}{{loadedInstructions}}{{end}}
{{define "skills"}}{{loadedSkills}}{{end}}
{{define "default"}}{{joinNonEmpty (render "base" .) (render "instructions" .) (render "skills" .)}}{{end}}`

// A child gets no commands or subagents block: by default it doesn't create sessions, it ends its turn.
const composedBase = `{{define "base"}}{{if .TopLevel}}{{joinNonEmpty (render "intro" .) (render "cli" .) (render "commands" .) (render "subagents" .)}}{{else}}{{joinNonEmpty (render "intro" .) (render "cli" .) (render "child" .)}}{{end}}{{end}}`

// Render renders the system prompt: the template in the file at path, or the built-in default when there is no file.
// used says whether a file was used. Instruction text, skill descriptions and the base are inserted as data, never
// parsed. A file that defines blocks and has no text of its own renders the default with those blocks.
func Render(path, base string, loaded Loaded, data Data) (text string, used bool, err error) {
	var source []byte
	if path != "" {
		source, err = os.ReadFile(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			path = ""
		case err != nil:
			return "", false, fmt.Errorf("%s:1: %w", path, errors.Unwrap(err))
		}
	}
	root := template.New("hark")
	depth := 0
	texts := blockTexts(base)
	root.Funcs(template.FuncMap{
		"loadedInstructions": loaded.instructionsText,
		"loadedSkills":       loaded.skillsText,
		"joinNonEmpty":       joinNonEmpty,
		"blockText":          func(name string) string { return texts[name] },
		"baseText":           func() string { return base },
		"render": func(name string, data any) (string, error) {
			// Each render starts text/template's own recursion limit again, so a loop through default needs ours.
			if depth++; depth > 100 {
				return "", errors.New("templates include each other without end")
			}
			defer func() { depth-- }()
			var out strings.Builder
			err := root.ExecuteTemplate(&out, name, data)
			return out.String(), err
		},
	})
	definitions := builtins
	if texts == nil {
		definitions += `{{define "base"}}{{baseText}}{{end}}`
	} else {
		definitions += composedBase
		for _, name := range blockNames {
			definitions += `{{define "` + name + `"}}{{blockText "` + name + `"}}{{end}}`
		}
	}
	if _, err := root.Parse(definitions); err != nil {
		return "", false, err
	}
	if path == "" {
		var out strings.Builder
		err := root.ExecuteTemplate(&out, "default", &data)
		return out.String(), false, err
	}
	if _, err := root.New(path).Parse(string(source)); err != nil {
		return "", true, errors.New(userError(path, err))
	}
	entry := "default"
	if t := root.Lookup(path); t != nil && t.Tree != nil && strings.TrimSpace(t.Tree.Root.String()) != "" {
		entry = path
	}
	var out strings.Builder
	if err := root.ExecuteTemplate(&out, entry, &data); err != nil {
		return "", true, errors.New(userError(path, err))
	}
	text = strings.TrimRight(out.String(), " \t\r\n")
	if text == "" {
		return "", true, fmt.Errorf("%s:1: the template renders nothing", path)
	}
	return text, true, nil
}

func (l Loaded) instructionsText() string {
	var sections []string
	for _, file := range l.Files {
		sections = append(sections, "Instructions from "+file.Path+":\n\n"+strings.TrimRight(file.Text, "\n"))
	}
	return strings.Join(sections, "\n\n")
}

func (l Loaded) skillsText() string {
	if len(l.Skills) == 0 {
		return ""
	}
	catalog := "Skills (when a skill's description matches the task, load it with `hark skill add NAME`):"
	for _, skill := range l.Skills {
		catalog += "\n- " + skill.Name + ": " + skill.Description
	}
	return catalog
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n\n")
}

var position = regexp.MustCompile(`^(\d+)(?::\d+)?: `)

// userError turns Go's "template: PATH:LINE:COL: message" into "PATH:LINE: message". A failure inside a nested
// render carries several such prefixes; the last one naming the user's file is the line to look at.
func userError(path string, err error) string {
	message := strings.ReplaceAll(err.Error(), "\n", " ")
	marker := "template: " + path + ":"
	i := strings.LastIndex(message, marker)
	if i < 0 {
		return path + ":1: " + strings.TrimPrefix(message, "template: ")
	}
	rest := message[i+len(marker):]
	if m := position.FindStringSubmatch(rest); m != nil {
		return path + ":" + m[1] + ": " + rest[len(m[0]):]
	}
	return path + ":1: " + rest
}
