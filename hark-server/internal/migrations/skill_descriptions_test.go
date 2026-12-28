package migrations

import (
	"reflect"
	"testing"
)

var shownSkills = []describedSkill{{Name: "review", Path: "/w/.agents/skills/review/SKILL.md"}, {Name: "notes", Path: "/h/.agents/skills/notes/SKILL.md"}}

func TestDescriptionsAreReadBackFromTheSkillListTheSessionWasShown(t *testing.T) {
	for name, prompt := range map[string]string{
		"skill add":  pastBase + "\n\n" + skillListHeaders[0] + "\n- review: Review code: carefully.\n- notes: Take notes.\n\nExtra --system text.",
		"skill read": pastBase + "\n\n" + skillListHeaders[1] + "\n- review: Review code: carefully.\n- notes: Take notes.",
		"cat":        pastBase + "\n\n" + pastSkillsHeader + "\n- review: Review code: carefully. (/w/.agents/skills/review/SKILL.md)\n- notes: Take notes. (/h/.agents/skills/notes/SKILL.md)",
	} {
		got, ok := shownDescriptions(prompt, shownSkills)
		if want := []string{"Review code: carefully.", "Take notes."}; !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, %v", name, got, ok)
		}
	}
}

func TestDescriptionsThatCantBeReadBackForCertainAreUnknown(t *testing.T) {
	header := skillListHeaders[0]
	for name, prompt := range map[string]string{
		"no list":                    pastBase,
		"two lists":                  pastBase + "\n\n" + header + "\n- review: A.\n- notes: B.\n\n" + header + "\n- review: A.\n- notes: B.",
		"a header quoted":            pastBase + "\n\nSee " + header + "\n\n" + header + "\n- review: A.\n- notes: B.",
		"another order":              pastBase + "\n\n" + header + "\n- notes: B.\n- review: A.",
		"a line too few":             pastBase + "\n\n" + header + "\n- review: A.",
		"a line too many":            pastBase + "\n\n" + header + "\n- review: A.\n- notes: B.\n- deploy: C.",
		"a blank description":        pastBase + "\n\n" + header + "\n- review:  \n- notes: B.",
		"no path in the oldest form": pastBase + "\n\n" + pastSkillsHeader + "\n- review: A.\n- notes: B.",
	} {
		if got, ok := shownDescriptions(prompt, shownSkills); ok {
			t.Errorf("%s: got %q, want unknown", name, got)
		}
	}
}
