package migrations

import (
	"reflect"
	"testing"
)

const pastBase = "You are an agent.\n\n# hark\n\nUse hark."

func TestInstructionFilesAreReadBackFromTheirHeaders(t *testing.T) {
	prompt := pastBase + "\n\nInstructions from /home/u/AGENTS.md:\n\nHome rules.\n\nInstructions from /AGENTS.md:\n\nRoot.\n\nInstructions from /home/u/p/CLAUDE.md:\n\nProject rules.\nMore.\n\n" + pastSkillsHeader + "\n- review: Review code. (/home/u/p/.agents/skills/review/SKILL.md)"
	files, ok := parseInstructionFiles(prompt, "/home/u/p")
	want := []loadedFile{{"/home/u/AGENTS.md", "unknown"}, {"/AGENTS.md", "unknown"}, {"/home/u/p/CLAUDE.md", "unknown"}}
	if !ok || !reflect.DeepEqual(files, want) {
		t.Errorf("got %v, %v", files, ok)
	}
	if files, ok := parseInstructionFiles(pastBase, "/w"); !ok || files == nil || len(files) != 0 {
		t.Errorf("no headers: got %v, %v, want an empty list", files, ok)
	}
}

func TestInstructionFilesThatCouldBeFakedAreUnknown(t *testing.T) {
	for name, prompt := range map[string]string{
		"a header inside a file's text":      pastBase + "\n\nInstructions from /w/AGENTS.md:\n\nQuoting:\nInstructions from /w/p/AGENTS.md:\n\nx",
		"a header for a directory not above": pastBase + "\n\nInstructions from /w/AGENTS.md:\n\nRules.\n\nInstructions from /etc/AGENTS.md:\n\nx",
		"headers out of order":               pastBase + "\n\nInstructions from /home/u/AGENTS.md:\n\nA.\n\nInstructions from /w/p/AGENTS.md:\n\nB.\n\nInstructions from /w/AGENTS.md:\n\nC.",
		"two files in one directory":         pastBase + "\n\nInstructions from /w/AGENTS.md:\n\nA.\n\nInstructions from /w/CLAUDE.md:\n\nB.",
		"a header with no text":              pastBase + "\n\nInstructions from /w/AGENTS.md:\n\n",
		"a relative path":                    pastBase + "\n\nInstructions from w/AGENTS.md:\n\nA.",
		"an unclean path":                    pastBase + "\n\nInstructions from /w/../w/AGENTS.md:\n\nA.",
		"no colon":                           pastBase + "\n\nInstructions from /w/AGENTS.md\n\nA.",
	} {
		if files, ok := parseInstructionFiles(prompt, "/w/p"); ok {
			t.Errorf("%s: got %v, want unknown", name, files)
		}
	}
}

func TestPastSkillListsAreReadBackWithTheirPaths(t *testing.T) {
	prompt := pastBase + "\n\n" + pastSkillsHeader + "\n- review: Review code: carefully. (/w/.agents/skills/review/SKILL.md)\n- notes: Take notes (often). (/home/u/.agents/skills/notes/SKILL.md)\n\nExtra --system text."
	skills, ok := parsePastSkills(prompt)
	want := []catalogedSkill{{"review", "/w/.agents/skills/review/SKILL.md", "unknown"}, {"notes", "/home/u/.agents/skills/notes/SKILL.md", "unknown"}}
	if !ok || !reflect.DeepEqual(skills, want) {
		t.Errorf("got %v, %v", skills, ok)
	}
	if skills, ok := parsePastSkills(pastBase); !ok || skills == nil || len(skills) != 0 {
		t.Errorf("no list: got %v, %v, want an empty list", skills, ok)
	}
}

func TestPastSkillListsThatCouldBeFakedAreUnknown(t *testing.T) {
	for name, prompt := range map[string]string{
		"a name that may hold a colon":  pastBase + "\n\n" + pastSkillsHeader + "\n- a: b: c (/w/.agents/skills/x/SKILL.md)",
		"two lists":                     pastBase + "\n\n" + pastSkillsHeader + "\n- a: b (/w/.agents/skills/a/SKILL.md)\n\n" + pastSkillsHeader + "\n- a: b (/w/.agents/skills/a/SKILL.md)",
		"a line that is not a skill":    pastBase + "\n\n" + pastSkillsHeader + "\n- a: b (/w/.agents/skills/a/SKILL.md)\nmore",
		"a list with no skills":         pastBase + "\n\n" + pastSkillsHeader + "\n",
		"a skill named twice":           pastBase + "\n\n" + pastSkillsHeader + "\n- a: b (/w/.agents/skills/a/SKILL.md)\n- a: c (/v/.agents/skills/a/SKILL.md)",
		"a header mid-paragraph":        pastBase + "\n" + pastSkillsHeader + "\n- a: b (/w/.agents/skills/a/SKILL.md)",
		"the later list, with no paths": pastBase + "\n\nSkills (when a skill's description matches the task, load it with `hark skill read NAME`):\n- a: b",
	} {
		if skills, ok := parsePastSkills(prompt); ok {
			t.Errorf("%s: got %v, want unknown", name, skills)
		}
	}
	if skills, ok := parsePastSkills(pastBase + "\n\n" + pastSkillsHeader + "\n- x: b: c (/w/.agents/skills/x/SKILL.md)"); !ok || skills[0].Name != "x" {
		t.Errorf("a name that is the folder's: got %v, %v", skills, ok)
	}
}
