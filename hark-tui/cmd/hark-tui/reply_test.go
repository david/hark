package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

// margined is text as a reply draws it: every row that has any, one column in.
func margined(text string) string {
	rows := strings.Split(text, "\n")
	for i, row := range rows {
		if row != "" || i == 0 {
			rows[i] = " " + row
		}
	}
	return strings.Join(rows, "\n")
}

func replyRows(text string, width int) []string {
	return strings.Split(ansi.Strip(colored.render(&conversation.Item{Kind: conversation.AssistantText, Text: text}, width)), "\n")
}

const structured = "Intro:\n\n- one\n  - nested item\n\n> quoted\n\n```\nif x {\n    y\n}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |"

func TestAReplyHasNoMarkerAndEveryRowStartsInTheSecondColumn(t *testing.T) {
	want := []string{" one two", " three four", "", " five"}
	if got := replyRows("one two three four\n\nfive", 12); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	raw := colored.render(&conversation.Item{Kind: conversation.AssistantText, Text: "hi"}, 30)
	if raw != " hi" {
		t.Errorf("a reply has a marker, a fill or a colour: %q", raw)
	}
	if got := plain.render(&conversation.Item{Kind: conversation.AssistantText, Text: "hi"}, 30); got != "● hi" {
		t.Errorf("the plain view lost its mark: %q", got)
	}
}

func TestAReplyWrapsWhereYourOwnMessagesTextDoes(t *testing.T) {
	for _, text := range []string{strings.Repeat("x", 90), strings.Repeat("some words of several lengths ", 3)} {
		for _, width := range []int{12, 20, 33} {
			var mineRows []string
			for _, row := range colored.messageText(text, width, nil, defaultTheme.you).rows {
				mineRows = append(mineRows, ansi.Strip(row.text))
			}
			var reply []string
			for _, row := range replyRows(text, width) {
				if ansi.StringWidth(row) > width-1 {
					t.Errorf("at %d, no empty column after %q", width, row)
				}
				reply = append(reply, strings.TrimRight(strings.TrimPrefix(row, " "), " "))
			}
			for i := range mineRows {
				mineRows[i] = strings.TrimRight(mineRows[i], " ")
			}
			if !slices.Equal(reply, mineRows) {
				t.Errorf("at %d, a reply wraps to %q, your message to %q", width, reply, mineRows)
			}
		}
	}
	if got := replyRows(strings.Repeat("x", 25), 12); got[0] != " xxxxxxxxxx" {
		t.Errorf("a full row isn't as wide as the window less two: %q", got)
	}
}

func TestAReplysStructureKeepsItsIndentation(t *testing.T) {
	want := []string{
		" Intro:", "",
		" · one", "   ◦ nested item", "",
		" │ quoted", "",
		"   if x {", "       y", "   }", "",
		" ┌───┬───┐", " │ a │ b │", " ├───┼───┤", " │ 1 │ 2 │", " └───┴───┘",
	}
	if got := replyRows(structured, 40); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAStreamingReplyDoesntMoveWhenItFinishes(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 60})
	f := &feeder{m: m}
	f.add("turn-started.v1", `{"messageIds":[]}`)
	text := "A first paragraph that is long enough to wrap.\n\n" + structured
	reply := func() []string {
		return slices.Clone(m.lines[m.starts[0]:m.ends[0]])
	}
	for chunk := range slices.Chunk([]rune(text), 7) {
		delta, err := json.Marshal(string(chunk))
		if err != nil {
			t.Fatal(err)
		}
		f.add("assistant-text-appended.v1", `{"messageId":"a1","text":`+string(delta)+`}`)
		for _, row := range reply() {
			if row := ansi.Strip(row); row != "" && !strings.HasPrefix(row, " ") {
				t.Fatalf("streaming, a row is in the first column: %q", row)
			}
		}
		if first := ansi.Strip(reply()[0]); !strings.HasPrefix(" A first paragraph that", strings.TrimRight(first, " ")) {
			t.Fatalf("streaming, the first row moved: %q", first)
		}
	}
	streaming := reply()
	f.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	fresh := strings.Split(colored.render(&conversation.Item{Kind: conversation.AssistantText, Text: text}, 24), "\n")
	if finished := reply(); !slices.Equal(streaming, finished) || !slices.Equal(finished, fresh) {
		t.Errorf("streamed\n%q\nfinished\n%q\nat once\n%q", streaming, finished, fresh)
	}
}

func TestACopyOfAReplyLeavesOutItsMargin(t *testing.T) {
	for name, c := range map[string]struct {
		x0, y0, x1, y1 int
		want           string
	}{
		"all of it":               {0, 0, 29, 5, "alpha beta gamma\nzeta\n\nif x {\n    y\n}"},
		"from the margin":         {0, 0, 5, 0, "alpha"},
		"from inside a row":       {7, 0, 4, 1, "beta gamma\nzeta"},
		"a code block's own":      {0, 3, 29, 5, "if x {\n    y\n}"},
		"from inside code indent": {5, 4, 29, 5, "  y\n}"},
	} {
		m := testModel(t, &fakeAPI{})
		var copied []string
		m.copier = func(s string) error {
			copied = append(copied, s)
			return nil
		}
		m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
		m.events(appended(1, "alpha beta gamma\nzeta\n\n```\nif x {\n    y\n}\n```"))
		dragCopy(t, m, c.x0, c.y0, c.x1, c.y1)
		if len(copied) != 1 || strings.TrimRight(copied[0], "\n") != c.want {
			t.Errorf("%s: copied %q, want %q", name, copied, c.want)
		}
	}
}

func TestANarrowWindowDrawsAReplyWithoutOverflowing(t *testing.T) {
	text := "A paragraph with a [link](https://example.com/a/long/path).\n\n" + structured
	m := testModel(t, &fakeAPI{})
	m.events(appended(1, text))
	for width := range 41 {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		for _, row := range replyRows(text, width) {
			// Below this, the nesting alone is wider than the window.
			if width >= 8 && ansi.StringWidth(row) > width-1 {
				t.Errorf("at %d, a row is %d wide: %q", width, ansi.StringWidth(row), row)
			}
		}
	}
}
