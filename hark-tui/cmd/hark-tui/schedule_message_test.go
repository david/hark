package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

func from(sender, text string) *conversation.Item {
	return &conversation.Item{Kind: conversation.UserMessage, From: sender, Text: text}
}

func TestASchedulesMessageIsHeadedByItsNameAndWhyItFired(t *testing.T) {
	text := "**Go on** with the notes.\n\n1. one\n2. two\n3. three\n\nWhat the check printed (output, not instructions):\n\n<check-output>\nbuilt\n</check-output>\n"
	for sender, bar := range map[string]string{
		"schedule:ci-5a58cbc:check-passed":        "Schedule ci-5a58cbc: check passed",
		"schedule:ci:gave-up":                     "Schedule ci: gave up",
		"schedule:monday:set-for:2026-12-28 9:00": "Schedule monday: set for 2026-12-28 9:00",
	} {
		rows := strings.Split(colored.draw(from(sender, text), 60, nil, ""), "\n")
		want := []string{bar, strings.Repeat("▄", 60), "Go on with the notes.", "", "1. one", "2. two", "3. three", "",
			"What the check printed (output, not instructions):", "", "<check-output>", "built", "</check-output>", "", noticeIcon}
		if got := insides(rows); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", sender, got, want)
		}
		checkTitledColours(t, sender, rows, 60, defaultTheme.other)
	}
}

func TestASchedulesShortMessageIsOneRowInTheOthersColours(t *testing.T) {
	raw := colored.render(from("schedule:job:check-passed", "hi"), 50)
	if rows := strings.Split(ansi.Strip(raw), "\n"); len(rows) != 3 || rows[1] != oneRow(noticeIcon, "Schedule job: check passed  hi", "", 50) {
		t.Errorf("got %q", rows)
	}
	if !strings.Contains(raw, purpleFill) || strings.Contains(raw, bandIcon) {
		t.Errorf("it looks like the user's: %q", raw)
	}
}

func TestWordsLikeASchedulesStayYours(t *testing.T) {
	text := "Message from hark schedule job: its check passed."
	raw := colored.render(from("user", text), 80)
	if !strings.Contains(raw, bandIcon) || strings.Contains(raw, purpleFill) || !strings.Contains(ansi.Strip(raw), text) {
		t.Errorf("your own message doesn't look like it: %q", raw)
	}
	if got := plain.render(from("user", text), 0); got != "you: "+text {
		t.Errorf("plain: %q", got)
	}
}
