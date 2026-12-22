package conversation

import (
	"slices"
	"testing"
)

func system(e *events, id, text string) *events {
	return e.add("message-received.v1", `{"messageId":"`+id+`","from":"system","text":"`+text+`"}`)
}

func fileSent(e *events, id, path, content string) *events {
	return e.add("file-change-sent.v1", `{"messageId":"`+id+`","path":"`+path+`","content":"`+content+`"}`)
}

func catalogSent(e *events, id, added, changed, removed string) *events {
	return e.add("catalog-change-sent.v1", `{"messageId":"`+id+`","added":`+added+`,"changed":`+changed+`,"removed":`+removed+`}`)
}

func withSkills() *events {
	return (&events{}).
		add("session-created.v1", `{"cwd":"/w/main"}`).
		add("skill-added.v1", `{"skill":"commit","path":"/w/main/.agents/skills/commit/SKILL.md"}`).
		add("skill-added.v1", `{"skill":"code-review","path":"/w/main/.agents/skills/code-review/SKILL.md"}`)
}

func shown(c *Conversation) []string {
	var got []string
	for _, it := range c.Items() {
		if it.FoldedInto == nil {
			got = append(got, it.Text)
		}
	}
	return got
}

func TestTheMessagesFromSystemThatStartATurnShowAsOneLine(t *testing.T) {
	e := withSkills().add("message-received.v1", `{"messageId":"u1","from":"user","text":"go"}`)
	system(e, "s1", "File /w/main/.agents/skills/commit/SKILL.md changed since you loaded it. Before you act on instructions from it, reload it with `hark context add /w/main/.agents/skills/commit/SKILL.md`.")
	fileSent(e, "s1", "/w/main/.agents/skills/commit/SKILL.md", "text")
	system(e, "s2", "File /w/main/AGENTS.md changed since you loaded it. Before you act on instructions from it, reload it with `hark context add /w/main/AGENTS.md`.")
	fileSent(e, "s2", "/w/main/AGENTS.md", "text")
	system(e, "s3", "File /w/main/.agents/skills/code-review/SKILL.md changed since you loaded it. Before you act on instructions from it, reload it with `hark context add /w/main/.agents/skills/code-review/SKILL.md`.")
	fileSent(e, "s3", "/w/main/.agents/skills/code-review/SKILL.md", "text")
	system(e, "s4", "Your skill catalog changed ...")
	catalogSent(e, "s4", `["deploy"]`, `[]`, `[]`)
	e.add("context-loaded.v1", `{}`).add("turn-started.v1", `{"messageIds":["u1","s1","s2","s3","s4"]}`)
	c := project(e)

	want := []string{"go", "skills commit, code-review and AGENTS.md changed; skill deploy added"}
	if got := shown(c); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	line := c.Items()[1]
	if line.Kind != ContextChanged || line.FoldedInto != nil || !slices.Equal(line.Context.Skills, []string{"commit", "code-review"}) || !slices.Equal(line.Context.Files, []string{"AGENTS.md"}) {
		t.Errorf("got %+v", line)
	}
}

func TestTheSentenceNamesEachKindOfChange(t *testing.T) {
	for want, cc := range map[string]ContextChange{
		"skill commit changed":                                   {Skills: []string{"commit"}},
		"skills a, b and c changed":                              {Skills: []string{"a", "b", "c"}},
		"AGENTS.md changed":                                      {Files: []string{"AGENTS.md"}},
		"AGENTS.md and ~/AGENTS.md changed":                      {Files: []string{"AGENTS.md", "~/AGENTS.md"}},
		"skill a and AGENTS.md changed":                          {Skills: []string{"a"}, Files: []string{"AGENTS.md"}},
		"data.bin changed (not text)":                            {NotText: []string{"data.bin"}},
		"skill x added; skill w updated; skills y and z removed": {Added: []string{"x"}, Changed: []string{"w"}, Removed: []string{"y", "z"}},
	} {
		if got := cc.Sentence(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestAFileIsNamedRelativeToTheCwdElseFromHomeElseInFull(t *testing.T) {
	e := withSkills()
	for i, p := range []string{"/w/main/AGENTS.md", "/w/main/doc/overview.md", "/w/AGENTS.md", "/home/u/Projects/hark/AGENTS.md", "/home/user/x.md", "/AGENTS.md", "/w/mainly.md", "/w/main/data.bin"} {
		id := string(rune('a' + i))
		system(e, id, "File changed.")
		content := "text"
		if p == "/w/main/data.bin" {
			content = "not-text"
		}
		fileSent(e, id, p, content)
	}
	c := New()
	c.SetHome("/home/u")
	for _, event := range e.list {
		c.Apply(event)
	}
	want := []string{"AGENTS.md, doc/overview.md, /w/AGENTS.md, ~/Projects/hark/AGENTS.md, /home/user/x.md, /AGENTS.md and /w/mainly.md changed; data.bin changed (not text)"}
	if got := shown(c); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWithNoHomeAFileOutsideTheCwdIsNamedInFull(t *testing.T) {
	e := withSkills()
	system(e, "a", "File changed.")
	fileSent(e, "a", "/home/u/AGENTS.md", "text")
	if got, want := shown(project(e)), []string{"/home/u/AGENTS.md changed"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAMessageFromSystemWithNoLinkingEventStaysInFull(t *testing.T) {
	e := withSkills()
	system(e, "s1", "File /w/main/AGENTS.md changed since you loaded it. Before you act on instructions from it, reload it with `hark context add /w/main/AGENTS.md`.")
	system(e, "s2", "File /w/main/plan.md changed since you loaded it. Before you act on instructions from it, reload it with `hark context add /w/main/plan.md`.")
	fileSent(e, "s2", "/w/main/plan.md", "text")
	want := []string{"File /w/main/AGENTS.md changed since you loaded it. Before you act on instructions from it, reload it with `hark context add /w/main/AGENTS.md`.", "plan.md changed"}
	c := project(e)
	if got := shown(c); !slices.Equal(got, want) || c.Items()[0].Kind != UserMessage {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestChangesSentAtTwoTurnsShowAsTwoLines(t *testing.T) {
	e := withSkills().add("message-received.v1", `{"messageId":"u1","from":"user","text":"one"}`)
	system(e, "s1", "File changed.")
	fileSent(e, "s1", "/w/main/AGENTS.md", "text")
	e.add("turn-started.v1", `{"messageIds":["u1","s1"]}`).add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	system(e, "s2", "File changed.")
	fileSent(e, "s2", "/w/main/.agents/skills/commit/SKILL.md", "text")
	e.add("message-received.v1", `{"messageId":"u2","from":"user","text":"two"}`)
	c := project(e)
	var lines []string
	for _, it := range c.Items() {
		if it.Kind == ContextChanged && it.FoldedInto == nil {
			lines = append(lines, it.Text)
		}
	}
	if want := []string{"AGENTS.md changed", "skill commit changed"}; !slices.Equal(lines, want) {
		t.Errorf("got %q, want %q", lines, want)
	}
}

func TestALinkingEventForAMessageNotFromSystemChangesNothing(t *testing.T) {
	e := (&events{}).add("message-received.v1", `{"messageId":"u1","from":"user","text":"hi"}`)
	fileSent(e, "u1", "/w/AGENTS.md", "text")
	c := project(e)
	if it := c.Items()[0]; it.Kind != UserMessage || it.Text != "hi" {
		t.Errorf("got %+v", it)
	}
}
