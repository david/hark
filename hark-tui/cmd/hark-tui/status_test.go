package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestAMessageTakesTheWholeBottomRowUntilItExpires(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.lifecycle(created("s1", ""), created("c1", "s1"))
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	rows := func() []string { return strings.Split(m.View().Content, "\n") }
	before, plain := rows(), m.statusText()
	last := len(before) - 1
	for text, want := range map[string]string{
		"interrupting…":                          "interrupting…",
		strings.Repeat("x", 38):                  strings.Repeat("x", 38),
		"the image wasn't pasted: " + brokenText: "the image wasn't pasted: the picture …",
	} {
		m.say(text)
		m.Update(nil)
		after := rows()
		if got := strings.TrimSpace(ansi.Strip(after[last])); got != want || m.statusText() != text {
			t.Errorf("the bottom row is %q, and plain %q, want %q", got, m.statusText(), want)
		}
		if len(after) != len(before) || ansi.StringWidth(after[last]) != 40 || strings.Join(after[:last], "\n") != strings.Join(before[:last], "\n") {
			t.Errorf("%q moved something:\n%q\nwas\n%q", text, after, before)
		}
	}
	m.Update(noticeExpired(m.noticeID))
	if after := rows(); strings.Join(after, "\n") != strings.Join(before, "\n") || m.statusText() != plain {
		t.Errorf("once it expired, the screen is\n%q\nwas\n%q", after, before)
	}
}

const brokenText = "the picture is broken"
