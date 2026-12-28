package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const commands = "## Commands\n\n- `hark x`\n  → {}. Do x."

func TestTheBlocksJoinBackIntoTheBasePrompt(t *testing.T) {
	texts := blockTexts(Base + "\n\n" + commands)
	if len(texts) != len(blockNames) {
		t.Fatalf("got %d blocks", len(texts))
	}
	for _, name := range blockNames {
		if !strings.HasPrefix(texts[name], "#") && name != "intro" {
			t.Errorf("block %s lost its heading: %q", name, texts[name])
		}
	}
	if strings.Join([]string{texts["intro"], texts["cli"], texts["subagents"], texts["child"]}, "\n\n") != Base {
		t.Error("the blocks don't join into base.md")
	}
	if texts["commands"] != commands {
		t.Errorf("got commands %q", texts["commands"])
	}
}

func TestATopLevelSessionGetsTheCommandsAndSubagentsAndAChildItsSpawnerRules(t *testing.T) {
	loaded := Loaded{
		Files:  []File{{Path: "/a/AGENTS.md", Text: "Be {{brief}}.\n"}},
		Skills: []Skill{{Name: "review", Description: "Review {{code}}.", Path: "/a/SKILL.md"}},
	}
	texts := blockTexts(Base)
	rest := "\n\nInstructions from /a/AGENTS.md:\n\nBe {{brief}}.\n\nSkills (when a skill's description matches the task, load it with `hark skill add NAME`):\n- review: Review {{code}}."
	got, used, err := Render("", Base+"\n\n"+commands, loaded, Data{TopLevel: true})
	want := strings.Join([]string{texts["intro"], texts["cli"], commands, texts["subagents"]}, "\n\n") + rest
	if err != nil || used || got != want {
		t.Errorf("top level: got %q, %v, %v", got, used, err)
	}
	got, _, err = Render("", Base+"\n\n"+commands, loaded, Data{})
	want = strings.Join([]string{texts["intro"], texts["cli"], texts["child"]}, "\n\n") + rest
	if err != nil || got != want {
		t.Errorf("child: got %q, %v", got, err)
	}
	if strings.Contains(got, "## Commands") || strings.Contains(got, "## Subagents") {
		t.Error("a child got the commands or the subagents block")
	}
}

func writeTemplate(t *testing.T, text string) string {
	path := filepath.Join(t.TempDir(), "system-prompt.md")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestARedefinedBlockReplacesOnlyItself(t *testing.T) {
	path := writeTemplate(t, `{{define "child"}}# Mine{{end}}`)
	got, used, err := Render(path, Base, Loaded{}, Data{})
	if err != nil || !used {
		t.Fatal(err)
	}
	texts := blockTexts(Base)
	want := strings.Join([]string{texts["intro"], texts["cli"], "# Mine"}, "\n\n")
	if got != want {
		t.Errorf("got %q", got)
	}
}

func TestATemplateIncludesTheDefaultAndKeepsLoadedTextVerbatim(t *testing.T) {
	path := writeTemplate(t, "{{if .TopLevel}}TOP{{end}}\n{{template \"default\" .}}\n\n")
	loaded := Loaded{Files: []File{{Path: "/a/AGENTS.md", Text: "{{oops}}"}}}
	got, _, err := Render(path, "Base.", loaded, Data{TopLevel: true})
	if err != nil || got != "TOP\nBase.\n\nInstructions from /a/AGENTS.md:\n\n{{oops}}" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestTemplateErrorsNameTheFileAndLine(t *testing.T) {
	for text, want := range map[string]string{
		"a\n{{if}}\n":                                ":2: ",
		"a\nb\n{{template \"nope\" .}}":              ":3: ",
		"{{.Nothing}}":                               ":1: ",
		"{{if false}}x{{end}}":                       ":1: the template renders nothing",
		"{{define \"skills\"}}{{.Nothing}}{{end}}":   "",
		"{{define \"base\"}}\n\n{{.Nothing}}{{end}}": ":3: ",
		"{{define \"child\"}}\n{{.Bad}}{{end}}":      ":2: ",
	} {
		path := writeTemplate(t, text)
		_, _, err := Render(path, Base, Loaded{}, Data{})
		if err == nil || !strings.HasPrefix(err.Error(), path+want) {
			t.Errorf("%q: got %v, want %s%s", text, err, path, want)
		}
	}
}

func TestATemplateThatIncludesItselfThroughDefaultIsRefused(t *testing.T) {
	for _, text := range []string{
		`{{define "base"}}{{template "default" .}}{{end}}`,
		`{{define "skills"}}{{template "default" .}} extra{{end}}`,
	} {
		path := writeTemplate(t, text)
		_, _, err := Render(path, Base, Loaded{}, Data{})
		if err == nil || !strings.HasPrefix(err.Error(), path+":1: ") {
			t.Errorf("%q: got %v", text, err)
		}
	}
}
