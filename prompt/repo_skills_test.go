package prompt

import (
	"path/filepath"
	"testing"
)

func TestRepoSkillsParse(t *testing.T) {
	var paths []string
	for _, glob := range []string{"../skills/*/SKILL.md", "../.agents/skills/*/SKILL.md"} {
		found, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, found...)
	}
	if len(paths) == 0 {
		t.Fatal("no skills found")
	}
	for _, path := range paths {
		if _, _, err := ReadSkill(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}
