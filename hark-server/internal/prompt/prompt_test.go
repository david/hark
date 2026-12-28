package prompt

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, text := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func skill(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\nlicense: MIT\n---\n\nBody.\n"
}

func paths(files []File) []string {
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	return got
}

func TestAGENTSMdWinsOverCLAUDEMdInTheSameDirectory(t *testing.T) {
	root := tree(t, map[string]string{
		"a/AGENTS.md":   "agents a",
		"a/CLAUDE.md":   "claude a",
		"a/b/CLAUDE.md": "claude b",
	})
	loaded := Resolve("", filepath.Join(root, "a/b"), DefaultFiles, DefaultSkills, root)
	if got, want := paths(loaded.Files), []string{root + "/a/AGENTS.md", root + "/a/b/CLAUDE.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHomeComesFirstAndOnceThenOutermostInward(t *testing.T) {
	root := tree(t, map[string]string{
		"AGENTS.md":            "root",
		"home/AGENTS.md":       "home",
		"home/p/AGENTS.md":     "project",
		"elsewhere/AGENTS.md":  "elsewhere",
		"home/p/sub/README.md": "",
	})
	home := filepath.Join(root, "home")
	inside := Resolve(home, filepath.Join(root, "home/p/sub"), DefaultFiles, DefaultSkills, root)
	if got, want := paths(inside.Files), []string{home + "/AGENTS.md", root + "/AGENTS.md", home + "/p/AGENTS.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("inside home: got %q, want %q", got, want)
	}
	outside := Resolve(home, filepath.Join(root, "elsewhere"), DefaultFiles, DefaultSkills, root)
	if got, want := paths(outside.Files), []string{home + "/AGENTS.md", root + "/AGENTS.md", root + "/elsewhere/AGENTS.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("outside home: got %q, want %q", got, want)
	}
}

func TestSkillsComeFromTheFirstSkillsDirectoryAndTheNearestWins(t *testing.T) {
	root := tree(t, map[string]string{
		".agents/skills/review/SKILL.md":   skill("review", "outer review"),
		".agents/skills/deploy/SKILL.md":   skill("deploy", "deploy it"),
		".claude/skills/ignored/SKILL.md":  skill("ignored", "never read"),
		"p/.claude/skills/review/SKILL.md": skill("review", "inner review"),
		"p/.claude/skills/notes.txt":       "not a skill",
	})
	loaded := Resolve("", filepath.Join(root, "p"), DefaultFiles, DefaultSkills, root)
	want := []Skill{
		{"deploy", "deploy it", root + "/.agents/skills/deploy/SKILL.md", Hash([]byte(skill("deploy", "deploy it")))},
		{"review", "inner review", root + "/p/.claude/skills/review/SKILL.md", Hash([]byte(skill("review", "inner review")))},
	}
	if !reflect.DeepEqual(loaded.Skills, want) {
		t.Errorf("got %+v, want %+v", loaded.Skills, want)
	}
}

func TestSkillsWithoutANameOrDescriptionAreSkippedWithAReason(t *testing.T) {
	root := tree(t, map[string]string{
		".agents/skills/a/SKILL.md": "---\ndescription: no name\n---\n",
		".agents/skills/b/SKILL.md": "---\nname: b\n---\n",
		".agents/skills/c/SKILL.md": "no frontmatter\n",
		".agents/skills/d/SKILL.md": "---\nname: \"d\"\ndescription: 'quoted'\n---\n",
	})
	loaded := Resolve("", root, DefaultFiles, DefaultSkills, root)
	if want := []Skill{{"d", "quoted", root + "/.agents/skills/d/SKILL.md", Hash([]byte("---\nname: \"d\"\ndescription: 'quoted'\n---\n"))}}; !reflect.DeepEqual(loaded.Skills, want) {
		t.Errorf("got %+v", loaded.Skills)
	}
	want := []Skipped{
		{root + "/.agents/skills/a/SKILL.md", "no name in the frontmatter"},
		{root + "/.agents/skills/b/SKILL.md", "no description in the frontmatter"},
		{root + "/.agents/skills/c/SKILL.md", "no frontmatter: the file must start with a --- line"},
	}
	if !reflect.DeepEqual(loaded.Skipped, want) {
		t.Errorf("got %+v, want %+v", loaded.Skipped, want)
	}
}

func TestSkillFoldersMayBeSymlinks(t *testing.T) {
	root := tree(t, map[string]string{
		"store/linked/SKILL.md":  skill("linked", "via symlink"),
		"store/file.txt":         "not a skill",
		".agents/skills/note.md": "not a skill",
	})
	skills := filepath.Join(root, ".agents/skills")
	for link, target := range map[string]string{
		"linked":   filepath.Join(root, "store/linked"),
		"gone":     filepath.Join(root, "store/missing"),
		"filelink": filepath.Join(root, "store/file.txt"),
	} {
		if err := os.Symlink(target, filepath.Join(skills, link)); err != nil {
			t.Fatal(err)
		}
	}
	loaded := Resolve("", root, DefaultFiles, DefaultSkills, root)
	if want := []Skill{{"linked", "via symlink", skills + "/linked/SKILL.md", Hash([]byte(skill("linked", "via symlink")))}}; !reflect.DeepEqual(loaded.Skills, want) {
		t.Errorf("got %+v, want %+v", loaded.Skills, want)
	}
	if len(loaded.Skipped) != 1 || loaded.Skipped[0].Path != skills+"/gone" || !strings.Contains(loaded.Skipped[0].Reason, "no such file") {
		t.Errorf("got %+v", loaded.Skipped)
	}
}

func TestTheSystemPromptJoinsItsSectionsInOrder(t *testing.T) {
	loaded := Loaded{
		Files:  []File{{Path: "/a/AGENTS.md", Text: "Be brief.\n"}},
		Skills: []Skill{{Name: "review", Description: "Review code.", Path: "/a/.agents/skills/review/SKILL.md"}},
	}
	got := SystemPrompt("Base.", loaded, "Extra.\n")
	want := "Base.\n\nInstructions from /a/AGENTS.md:\n\nBe brief.\n\nSkills (when a skill's description matches the task, load it with `hark skill add NAME`):\n- review: Review code.\n\nExtra.\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := SystemPrompt("Base.", Loaded{}, ""); got != "Base." {
		t.Errorf("with nothing found: got %q", got)
	}
}

func TestReadingASkillDropsItsFrontmatter(t *testing.T) {
	root := tree(t, map[string]string{"SKILL.md": "---\r\nname: review\r\ndescription: Review code.\r\n---\r\n\r\n# Review\r\n\r\nRead it.\r\n"})
	skill, body, err := ReadSkill(filepath.Join(root, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if skill.Name != "review" || body != "# Review\n\nRead it.\n" {
		t.Errorf("got %+v %q", skill, body)
	}
}

func TestSkillDescriptionsMayBeBlockScalars(t *testing.T) {
	cases := map[string]string{
		"a": "description: >\n  one\n  two\nlicense: MIT",
		"b": "description: |\n  one\n  two\nlicense: MIT",
		"c": "description: >-\n  one\n\n  two\n",
		"d": "description: |-\n    one\n    two\n",
		"e": "description: >+\n  one\n  two\n\n",
		"f": "description: one\n  two\nlicense: MIT",
	}
	files := map[string]string{}
	for name, body := range cases {
		files[".agents/skills/"+name+"/SKILL.md"] = "---\nname: " + name + "\n" + body + "\n---\n"
	}
	files[".agents/skills/g/SKILL.md"] = "---\nname: g\ndescription: >\nlicense: MIT\n---\n"
	files[".agents/skills/h/SKILL.md"] = "---\nname: h\ndescription: |-\n---\n"
	root := tree(t, files)
	loaded := Resolve("", root, DefaultFiles, DefaultSkills, root)
	got := map[string]string{}
	for _, s := range loaded.Skills {
		got[s.Name] = s.Description
	}
	want := map[string]string{"a": "one two", "b": "one two", "c": "one two", "d": "one two", "e": "one two", "f": "one two"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if len(loaded.Skipped) != 2 || loaded.Skipped[0].Reason != "no description in the frontmatter" {
		t.Errorf("skipped %+v", loaded.Skipped)
	}
}

func TestInvalidYAMLFrontmatterIsSkippedWithAReason(t *testing.T) {
	root := tree(t, map[string]string{".agents/skills/i/SKILL.md": "---\nname: i\ndescription: [unclosed\n---\n"})
	loaded := Resolve("", root, DefaultFiles, DefaultSkills, root)
	if len(loaded.Skipped) != 1 || !strings.HasPrefix(loaded.Skipped[0].Reason, "invalid frontmatter: ") {
		t.Errorf("skipped %+v", loaded.Skipped)
	}
}

func TestAnInstructionFileCarriesTheSHA256OfItsText(t *testing.T) {
	root := tree(t, map[string]string{"AGENTS.md": "Be brief.\n\n"})
	loaded := Resolve("", root, DefaultFiles, DefaultSkills, root)
	if len(loaded.Files) != 1 || loaded.Files[0].SHA256 != Hash([]byte("Be brief.\n\n")) || len(loaded.Files[0].SHA256) != 64 {
		t.Errorf("got %+v", loaded.Files)
	}
}

func TestFilesThatAreNotUTF8TextOrNotRegularAreSkipped(t *testing.T) {
	root := tree(t, map[string]string{
		"AGENTS.md":                 "caf\xe9\n",
		".agents/skills/a/SKILL.md": "---\nname: a\ndescription: caf\xe9\n---\n",
		".agents/skills/b/SKILL.md": skill("b", "fine"),
	})
	if err := os.MkdirAll(filepath.Join(root, ".agents/skills/c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, ".agents/skills/c/SKILL.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := Resolve("", root, DefaultFiles, DefaultSkills, root)
	if len(loaded.Files) != 0 || len(loaded.Skills) != 1 || loaded.Skills[0].Name != "b" {
		t.Errorf("got files %+v, skills %+v", loaded.Files, loaded.Skills)
	}
	want := []Skipped{
		{root + "/AGENTS.md", "the file is not UTF-8 text"},
		{root + "/.agents/skills/a/SKILL.md", "the file is not UTF-8 text"},
		{root + "/.agents/skills/c/SKILL.md", "unreadable: not a regular file"},
	}
	if !reflect.DeepEqual(loaded.Skipped, want) {
		t.Errorf("got %+v, want %+v", loaded.Skipped, want)
	}
}
