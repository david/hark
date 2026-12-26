package main

import (
	"encoding/json/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
	"hark/client/conversation"
)

func reply(text string, width int) string {
	return plain.render(&conversation.Item{Kind: conversation.AssistantText, Text: text}, width)
}

func TestAReplyRendersAsMarkdown(t *testing.T) {
	for _, test := range []struct {
		name, text string
		width      int
		want       string
	}{
		{"inline markup", "Some **bold**, *italic*, `code`, ~~gone~~ and \\*escaped\\* &amp; text", 0,
			"● Some bold, italic, code, gone and *escaped* & text"},
		{"a single line break is kept", "one\ntwo  \nthree\n\nfour", 0,
			"● one\n  two\n  three\n\n  four"},
		{"headings", "# One\ntext\n\nTwo\n---", 0,
			"● One\n  text\n\n  Two"},
		{"a link shows its address when it differs", "[docs](https://example.com) and [https://e.com](https://e.com) and <https://a.com>", 0,
			"● docs (https://example.com) and https://e.com and https://a.com"},
		{"a reference link defined later", "see [x]\n\n[x]: https://e.com", 0,
			"● see x (https://e.com)"},
		{"lists hang their wrapped lines", "- one two three\n- four\n  - nested\n  - [x] done", 14,
			"● · one two\n    three\n  · four\n    ◦ nested\n    ◦ [x] done"},
		{"an ordered list keeps its start", "3. three\n4) no\n\n7. seven\n8. eight", 0,
			"● 3. three\n  4) no\n\n  7. seven\n  8. eight"},
		{"a loose list is spaced", "- a\n\n- b", 0,
			"● · a\n\n  · b"},
		{"a blockquote", "> quoted\n>\n> more", 0,
			"● │ quoted\n  │\n  │ more"},
		{"a code block is verbatim, tabs expanded and long lines cut", "```go\nfunc f() {\n\treturn **x**\n}\n\n```", 14,
			"●   func f() {\n        return\n     **x**\n    }"},
		{"an unclosed fence runs to the end", "text\n```\ncode\n\n# not a heading", 0,
			"● text\n    code\n\n    # not a heading"},
		{"a thematic break", "a\n\n---\n\nb", 6,
			"● a\n\n  ────\n\n  b"},
		{"raw HTML shows as written", "<div>x</div>\n\na <b>b</b>", 0,
			"● <div>x</div>\n\n  a <b>b</b>"},
		{"a table", "| a | bb |\n|:--|---:|\n| 1 | 2 |", 0,
			"● ┌───┬────┐\n  │ a │ bb │\n  ├───┼────┤\n  │ 1 │  2 │\n  └───┴────┘"},
		{"a table too wide for the width", "| a | b |\n|---|---|\n| 1 | 2 |", 10,
			"● a | b\n  1 | 2"},
		{"a narrow cell wraps to one character", "| Description | A |\n|---|---|\n| value | 10 |", 21,
			"● ┌─────────────┬───┐\n  │ Description │ A │\n  ├─────────────┼───┤\n  │ value       │ 1 │\n  │             │ 0 │\n  └─────────────┴───┘"},
		{"a character too wide for its cell", "| Description | A |\n|---|---|\n| value | 頁12 |", 21,
			"● Description | A\n  value | 頁12"},
		{"a tab in a cell", "| name | id |\n|---|---|\n| abc | a\tb |", 18,
			"● ┌──────┬───────┐\n  │ name │ id    │\n  ├──────┼───────┤\n  │ abc  │ a   b │\n  └──────┴───────┘"},
		{"an empty reply", "", 0, "● "},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := reply(test.text, test.width); got != test.want {
				t.Errorf("got\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}

func TestATableNarrowerThanItsTextWrapsItsCells(t *testing.T) {
	got := reply("| name | description |\n|---|---|\n| a | a rather long description |", 24)
	lines := strings.Split(got, "\n")
	for _, line := range lines {
		if ansi.StringWidth(line) > 24 {
			t.Errorf("a line is wider than 24: %q", line)
		}
	}
	if !strings.Contains(got, "description") || len(lines) < 6 {
		t.Errorf("the cells didn't wrap:\n%s", got)
	}
}

const timeTable = "| key | set | why |\n|---|---|---|\n| utc | off | The time under each message |"

func TestATableKeepsItsTextWhenResized(t *testing.T) {
	var cache blockCache
	for width := 10; width <= 60; width++ {
		got := joined(plain.markdown(timeTable, width, &cache))
		text := strings.FieldsFunc(got, func(r rune) bool { return strings.ContainsRune(borders+" |\n", r) })
		if strings.Join(text, "") != "keysetwhyutcoffThetimeundereachmessage" {
			t.Errorf("at %d, the table lost text:\n%s", width, got)
		}
		if width >= 19 && !strings.HasSuffix(got, "┘") {
			t.Errorf("at %d, no right border:\n%s", width, got)
		}
		for line := range strings.SplitSeq(got, "\n") {
			if ansi.StringWidth(line) > min(width, 43) {
				t.Errorf("at %d, too wide: %q", width, line)
			}
		}
	}
}

func TestADoubleClickInYourTableCopiesOneWord(t *testing.T) {
	for _, width := range []int{20, 41, 44, 60} {
		m, copied := selecting(t, width, nil)
		m.events(fromYou(1, "m1", timeTable))
		x, y := find(t, m, "message")
		clickCopy(t, m, x, y, 2)
		if !slices.Equal(*copied, []string{"message"}) {
			t.Errorf("at %d, double click copied %q", width, *copied)
		}
	}
}

func TestAColoredReplyIsThePlainOneStyledAndFitsTheWidth(t *testing.T) {
	text := sampleReply + "\n> a **quote** that is long enough to wrap at a narrow width\n\n- a [link](https://example.com/a/rather/long/path) in a list\n\n---\n"
	for _, width := range []int{8, 20, 40, 100} {
		got := colored.render(&conversation.Item{Kind: conversation.AssistantText, Text: text}, width)
		if !strings.Contains(got, "\x1b[") {
			t.Fatalf("at %d, nothing is styled", width)
		}
		// The plain one's mark and indent are two columns, the coloured one's margins one on each side.
		unmarked := strings.Split(plain.render(&conversation.Item{Kind: conversation.AssistantText, Text: text}, width), "\n")
		for i, line := range unmarked {
			unmarked[i] = strings.TrimPrefix(strings.TrimPrefix(line, "● "), "  ")
		}
		if stripped, want := ansi.Strip(got), margined(strings.Join(unmarked, "\n")); stripped != want {
			t.Errorf("at %d, stripped\n%s\nwant\n%s", width, stripped, want)
		}
		for line := range strings.SplitSeq(got, "\n") {
			if ansi.StringWidth(line) > width {
				t.Errorf("at %d, a line is %d wide: %q", width, ansi.StringWidth(line), line)
			}
			if last := strings.LastIndex(line, "\x1b["); last >= 0 && !strings.HasPrefix(line[last:], "\x1b[m") {
				t.Errorf("at %d, a line leaves a style open: %q", width, line)
			}
		}
	}
}

func TestThePlainViewRendersOnlyRepliesAsMarkdown(t *testing.T) {
	c := project((&events{}).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"**mine**"}`).
		add("message-received.v1", `{"messageId":"m2","from":"session:abc","text":"# theirs"}`).
		add("turn-started.v1", `{"messageIds":["m1","m2"]}`).
		add("assistant-text-appended.v1", `{"messageId":"a1","text":"**reply**"}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","command":"echo '**x**'","description":"Print **x**"}`).
		add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"**x**\n","stderr":""}`).
		add("turn-ended.v1", `{"reason":"error","errors":["**boom**"]}`))
	want := "you: **mine**\nSession abc: # theirs\n● reply\n✓ Print **x**\n✗ failed\n  **boom**"
	if got := transcript(c); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func appended(position int64, text string) client.Event {
	data, _ := json.Marshal(map[string]string{"messageId": "a1", "text": text})
	return client.Event{Position: position, Type: "assistant-text-appended.v1", Data: data}
}

func TestAStreamingReplyShowsAsMarkdownAndAnOpenFenceAsCode(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	m.events(appended(1, "Run **this**:\n\n```sh\necho # one\n"))
	if want := "● Run this:\n\n    echo # one\nstatus:"; !strings.Contains(m.snapshot, want) {
		t.Errorf("with the fence open:\n%s\nwant %q", m.snapshot, want)
	}
	m.events(appended(2, "# two\n```\n# Done\n"))
	if want := "● Run this:\n\n    echo # one\n    # two\n  Done\nstatus:"; !strings.Contains(m.snapshot, want) {
		t.Errorf("with the fence closed:\n%s\nwant %q", m.snapshot, want)
	}
	var lines []string
	for line := range strings.SplitSeq(ansi.Strip(m.view.View()), "\n") {
		lines = append(lines, strings.TrimRight(line, " "))
	}
	if view := strings.Join(lines, "\n"); !strings.Contains(view, " Run this:\n\n   echo # one\n   # two\n Done") {
		t.Errorf("the view:\n%s", view)
	}
}

const streamed = "Intro with a [ref] used before it is defined.\n\n# Heading\n\n- one\n- two\n  - nested\n\n1. first\n2. second\n\n```go\nfunc f() {\n\treturn\n}\n```\n\n| a | b |\n|---|--:|\n| 1 | 2 |\n| 3 | 4 |\n\nSetext title\n============\n\n> quoted\n> more\n\n[ref]: https://example.com/ref\n\nThe end, with **bold** and `code`.\n"

func TestAStreamedReplyLooksTheSameAsOneRenderedAtOnce(t *testing.T) {
	for _, width := range []int{20, 60} {
		var cache blockCache
		runes := []rune(streamed)
		for i := range len(runes) + 1 {
			prefix := string(runes[:i])
			got := joined(colored.markdown(prefix, width, &cache))
			if want := joined(colored.markdown(prefix, width, nil)); got != want {
				t.Fatalf("at %d columns, after %q:\ngot\n%s\nwant\n%s", width, prefix, got, want)
			}
		}
	}
}

func TestADeltaRendersOnlyTheLastBlockAgain(t *testing.T) {
	var cache blockCache
	text := "# Title\n\n- one\n- two\n\n```\ncode\n```\n\nlast"
	colored.markdown(text, 40, &cache)
	if cache.renders != 4 {
		t.Fatalf("the first render drew %d blocks, want 4", cache.renders)
	}
	colored.markdown(text+" paragraph", 40, &cache)
	if cache.renders != 5 {
		t.Errorf("a delta drew %d blocks, want 1", cache.renders-4)
	}
	colored.markdown(text+" paragraph", 30, &cache)
	if cache.renders != 9 {
		t.Errorf("a new width drew %d blocks, want all 4", cache.renders-5)
	}
}

// A delta's text is the whole reply, so a cached block that pointed into it would keep every delta alive.
func TestACachedBlockDoesntHoldOnToTheReply(t *testing.T) {
	var cache blockCache
	text := strings.Repeat("A paragraph.\n\n", 10)
	colored.markdown(text, 40, &cache)
	start := uintptr(unsafe.Pointer(unsafe.StringData(text)))
	for _, block := range cache.blocks {
		if at := uintptr(unsafe.Pointer(unsafe.StringData(block.source))); at >= start && at < start+uintptr(len(text)) {
			t.Fatalf("the cached block %q points into the reply", block.source)
		}
	}
	runtime.KeepAlive(text)
}

func TestTheCacheKnowsWhichLinesAreCodeAfterADelta(t *testing.T) {
	var cache blockCache
	text := "# Title\n\n- one\n- two\n\n```\ncode\nmore\n```\n\nlast"
	var code []int
	for _, delta := range []string{text, text + " line\n\n    indented"} {
		code = nil
		for i, r := range colored.markdown(delta, 40, &cache) {
			if r.kind == lineRow && r.left == codeShift {
				code = append(code, i)
			}
		}
	}
	if want := []int{5, 6, 10}; !slices.Equal(code, want) {
		t.Errorf("code lines %v, want %v", code, want)
	}
}

func TestTheTUIsBulletsAreSmallAndATypedOneIsKept(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"typed • here"}`)
	f.add("turn-started.v1", `{"messageIds":["m1"]}`)
	f.add("assistant-text-appended.v1", `{"messageId":"a1","text":"said • so\n\n- item"}`)
	f.add("turn-ended.v1", `{"reason":"completed","errors":[],"usage":{"inputTokens":110,"outputTokens":20}}`)

	got := m.shown()
	for _, want := range []string{"typed • here", "said • so", " · item", "· ↑ 110 ↓ 20"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "•"); n != 2 {
		t.Errorf("%d big bullets, want only the two typed ones:\n%s", n, got)
	}
}
