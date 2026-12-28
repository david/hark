package main

import (
	"encoding/json/jsontext"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/conversation"
)

func changedNotice(path string) string {
	return "File " + path + " changed since you loaded it. Before you act on instructions from it, reload it with `hark context add " + path + "`."
}

func contextEvents() []client.Event {
	var list []client.Event
	add := func(typ, data string) {
		list = append(list, client.Event{Event: api.Event{Position: int64(len(list) + 1), Type: typ, Data: jsontext.Value(data), Metadata: jsontext.Value(`{"actor":"system"}`)}})
	}
	add("session-created.v1", `{"cwd":"/w/main"}`)
	add("skill-added.v1", `{"skill":"commit","path":"/w/main/.agents/skills/commit/SKILL.md"}`)
	add("message-received.v1", `{"messageId":"u1","from":"user","text":"go"}`)
	add("message-received.v1", `{"messageId":"s1","from":"system","text":"`+changedNotice("/w/main/.agents/skills/commit/SKILL.md")+`"}`)
	add("file-change-sent.v1", `{"messageId":"s1","path":"/w/main/.agents/skills/commit/SKILL.md","content":"text"}`)
	add("message-received.v1", `{"messageId":"s2","from":"system","text":"`+changedNotice("/w/main/AGENTS.md")+`"}`)
	add("file-change-sent.v1", `{"messageId":"s2","path":"/w/main/AGENTS.md","content":"text"}`)
	add("turn-started.v1", `{"messageIds":["u1","s1","s2"]}`)
	return list
}

func TestAContextChangeIsOneDimLineWithTheRefreshIcon(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.events(contextEvents()...)
	view := ansi.Strip(strings.Join(m.lines, "\n"))
	if !strings.Contains(view, " "+contextGlyph+"  skill commit and AGENTS.md changed") || strings.Contains(view, "long") || strings.Contains(view, "reload it") {
		t.Errorf("got\n%s", view)
	}
	it := &conversation.Item{Kind: conversation.ContextChanged, Text: "skill commit changed"}
	if got, want := colored.render(it, 60), colored.dim(" "+contextGlyph+"  skill commit changed"); got != want {
		t.Errorf("got %q, want the dim line %q", got, want)
	}
}

func TestAContextChangeInAPlainTerminalStartsWithTheArrow(t *testing.T) {
	it := &conversation.Item{Kind: conversation.ContextChanged, Text: "skill commit changed"}
	if got := plain.render(it, 80); got != "↻ skill commit changed" {
		t.Errorf("got %q", got)
	}
}

func TestALongContextChangeWrapsUnderItsText(t *testing.T) {
	it := &conversation.Item{Kind: conversation.ContextChanged, Text: "skills commit, code-review and AGENTS.md changed"}
	rows := strings.Split(ansi.Strip(colored.render(it, 30)), "\n")
	want := []string{" " + contextGlyph + "  skills commit, code-review", "    and AGENTS.md changed"}
	if !slices.Equal(rows, want) {
		t.Errorf("got %q, want %q", rows, want)
	}
}

func TestCopyingAContextChangeCopiesItsLine(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.events(contextEvents()...)
	rows := strings.Split(ansi.Strip(strings.Join(m.lines, "\n")), "\n")
	row := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "changed") })
	if row < 0 {
		t.Fatalf("no line: %q", rows)
	}
	dragCopy(t, m, 0, row, 59, row)
	if len(copied) != 1 || strings.TrimRight(copied[0], "\n") != "skill commit and AGENTS.md changed" {
		t.Errorf("copied %q", copied)
	}
}
