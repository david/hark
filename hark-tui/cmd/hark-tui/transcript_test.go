package main

import (
	"encoding/json/jsontext"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/conversation"
)

type events struct {
	list     []client.Event
	position int64
}

func (e *events) add(typ, data string, metadata ...string) *events {
	e.position++
	meta := `{"actor":"user"}`
	if len(metadata) > 0 {
		meta = metadata[0]
	}
	e.list = append(e.list, client.Event{Event: api.Event{Position: e.position, Type: typ, Data: jsontext.Value(data), Metadata: jsontext.Value(meta)}})
	return e
}

func project(e *events) *conversation.Conversation {
	c := conversation.New()
	for _, event := range e.list {
		c.Apply(event)
	}
	return c
}

func transcript(c *conversation.Conversation) string {
	var lines []string
	for _, it := range append(slices.Clip(c.Items()), c.Queued()...) {
		if it.FoldedInto != nil {
			continue
		}
		lines = append(lines, plain.render(it, 0))
	}
	return strings.Join(lines, "\n")
}

func TestATurnShowsTheMessageStreamedRepliesAndBashCalls(t *testing.T) {
	e := (&events{}).
		add("session-created.v1", `{"sessionId":"s"}`).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`).
		add("turn-started.v1", `{"turnId":"t1","messageIds":["m1"]}`).
		add("assistant-thinking-appended.v1", `{"messageId":"a1","text":"secret thoughts"}`).
		add("assistant-text-appended.v1", `{"messageId":"a1","text":"Let me "}`).
		add("assistant-text-appended.v1", `{"messageId":"a1","text":"look."}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","command":"seq 1 8","description":"Count to 8","env":{},"stdin":""}`).
		add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"1\n2\n3\n4\n5\n6\n7\n8\n","stderr":""}`).
		add("assistant-message-completed.v1", `{"messageId":"a1"}`).
		add("assistant-text-appended.v1", `{"messageId":"a2","text":"Done."}`).
		add("some-future-event.v3", `{"whatever":1}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[],"durationMs":5,"newMember":true}`)
	c := project(e)
	want := strings.Join([]string{
		"you: hello",
		"● Let me look.",
		"✓ Count to 8",
		"● Done.",
		"· completed",
	}, "\n")
	if got := transcript(c); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if c.Status() != conversation.Idle {
		t.Errorf("status %s, want idle", c.Status())
	}
}

func TestAMessageReceivedDuringATurnIsQueuedUntilATurnTakesIt(t *testing.T) {
	e := (&events{}).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"one"}`).
		add("turn-started.v1", `{"messageIds":["m1"]}`).
		add("message-received.v1", `{"messageId":"m2","from":"session:abc","text":"two"}`)
	c := project(e)
	if got, want := transcript(c), "you: one\nSession abc: two (queued)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if c.Status() != conversation.Running {
		t.Errorf("status %s, want running", c.Status())
	}
	e.add("assistant-text-appended.v1", `{"messageId":"a1","text":"still on one"}`)
	if got, want := transcript(project(e)), "you: one\n● still on one\nSession abc: two (queued)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	e.add("turn-ended.v1", `{"reason":"interrupted","errors":[]}`).
		add("turn-started.v1", `{"messageIds":["m2"]}`).
		add("assistant-text-appended.v1", `{"messageId":"a2","text":"session:abc: two"}`)
	want := "you: one\n● still on one\n· interrupted by you\nSession abc: two\n● session:abc: two"
	if got := transcript(project(e)); got != want {
		t.Errorf("after its turn started: got %q, want %q", got, want)
	}
}

func TestATurnEndShowsWhoInterruptedItOrWhyItFailed(t *testing.T) {
	e := (&events{}).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","command":"sleep 30","description":"Sleep for 30 seconds"}`).
		add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":130,"stdout":"","stderr":"hark: interrupted"}`).
		add("turn-ended.v1", `{"reason":"interrupted","errors":[]}`, `{"actor":"user","client":"hark-tui"}`).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("turn-ended.v1", `{"reason":"error","errors":["boom","bang"]}`).
		add("context-replaced.v1", `{}`).
		add("session-killed.v1", `{"sessionId":"s"}`, `{"actor":"session:p1"}`)
	c := project(e)
	want := strings.Join([]string{
		"✗ Sleep for 30 seconds",
		"· interrupted by you",
		"✗ failed", "  boom", "  bang",
		"· context replaced",
		"· session killed by session p1",
	}, "\n")
	if got := transcript(c); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if c.Status() != conversation.Killed {
		t.Errorf("status %s, want killed", c.Status())
	}
}

func TestALongCompactionFailureWrapsAndIsCapped(t *testing.T) {
	failure := func(reason string) *conversation.Item {
		return project((&events{}).
			add("run-requested.v1", `{"runId":"r","command":["hark-claude-compact","s"]}`).
			add("run-ended.v1", `{"runId":"r","exitCode":1,"stderr":"error: `+reason+`"}`)).Items()[0]
	}
	got := plain.render(failure(`claude exited:\nboom and much more`), 30)
	if want := "· compaction failed: claude\n  exited: boom and much more"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	got = plain.render(failure(strings.Repeat("é", 400)), 0)
	if want := "· compaction failed: " + strings.Repeat("é", 299) + "…"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestABashCallShowsItsDescriptionInsteadOfItsCommand(t *testing.T) {
	e := (&events{}).add("tool-call-requested.v1", `{"toolCallId":"c1","command":"rg \"some string\" src","description":"Search for \"some string\""}`)
	if got, want := transcript(project(e)), "⠋ Search for \"some string\""; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestARunningBashCallAndALongDescriptionAreCollapsed(t *testing.T) {
	e := (&events{}).add("tool-call-requested.v1", `{"toolCallId":"c1","command":"true","description":"a\nb\nc\nd\ne"}`)
	got := transcript(project(e))
	if want := "⠋ a\n  b\n  c\n  … 2 more lines"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if lines := strings.Split(colored.render(project(e).Items()[0], 4), "\n"); slices.ContainsFunc(lines, func(l string) bool { return len([]rune(ansi.Strip(l))) > 4 }) {
		t.Errorf("a line is wider than 4 columns: %q", lines)
	}
}

func TestAFinishedBashCallShowsOnlyItsStateAndDescription(t *testing.T) {
	e := (&events{}).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Pass"}`).
		add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"out\n","stderr":"err\n"}`).
		add("tool-call-requested.v1", `{"toolCallId":"c2","description":"Fail"}`).
		add("tool-call-completed.v1", `{"toolCallId":"c2","exitCode":3,"stdout":"out\n","stderr":"err\n"}`).
		add("tool-call-requested.v1", `{"toolCallId":"c3","description":"Never finish"}`).
		add("turn-ended.v1", `{"reason":"error","errors":["the server stopped during the turn"]}`).
		add("tool-call-completed.v1", `{"toolCallId":"c3","exitCode":0}`)
	c := project(e)
	want := "✓ Pass\n✗ Fail\n✗ Never finish\n✗ failed\n  the server stopped during the turn"
	if got := transcript(c); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := colored.render(c.Items()[0], 0); !strings.HasPrefix(got, " "+colored.succeeded(okGlyph)+"  ") {
		t.Errorf("a call that exits 0 isn't marked with a green ✓: %q", got)
	}
	for _, it := range c.Items()[1:3] {
		if got := colored.render(it, 0); !strings.HasPrefix(got, " "+colored.failed(failGlyph)+"  ") {
			t.Errorf("a failed or unfinished call isn't marked with a red ✗: %q", got)
		}
	}
	if got := colored.render(c.Items()[0], 0); !strings.Contains(got, colored.bash("Pass")) {
		t.Errorf("the description lost its colour: %q", got)
	}
}

func TestACallStillRunningWhenTheSessionIsKilledShowsFailed(t *testing.T) {
	e := (&events{}).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Sleep"}`).
		add("session-killed.v1", `{"sessionId":"s"}`, `{"actor":"user"}`)
	if got, want := transcript(project(e)), "✗ Sleep\n· session killed by user"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAWrappedBashCallHeadlineKeepsItsIndent(t *testing.T) {
	it := &conversation.Item{Kind: conversation.BashCall, Description: "Search the whole source tree for the string\nthen count the matches"}
	want := "⠋ Search the whole\n  source tree for\n  the string\n  then count the\n  matches"
	for _, s := range []styles{plain, colored} {
		if got := ansi.Strip(s.render(it, 20+narrower(s))); got != iconic(s, want) {
			t.Errorf("got\n%s\nwant\n%s", got, iconic(s, want))
		}
	}
}

// iconic turns what the plain style prints into what the coloured one does: each entry's mark becomes its icon after a
// blank column and two spaces, and the lines under it move two columns right.
func iconic(s styles, text string) string {
	if !s.ansi {
		return text
	}
	marks := []struct{ plain, glyph string }{
		{"✗ failed", failedGlyph + "  failed"}, {"· completed", doneGlyph + "  completed"},
		{"· interrupted", stoppedGlyph + "  interrupted"},
		{"✓ ", okGlyph + "  "}, {"✗ ", failGlyph + "  "}, {"⠋ ", runningGlyph + "  "}, {"≡ ", foldedGlyph + "  "}, {"· ", "·  "},
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		for _, m := range marks {
			if strings.HasPrefix(line, m.plain) {
				lines[i] = " " + m.glyph + strings.TrimPrefix(line, m.plain)
				break
			}
		}
		if lines[i] == line && line != "" {
			lines[i] = "  " + line
		}
	}
	return strings.Join(lines, "\n")
}

// narrower is how much narrower the plain style's width is than the coloured one's for the same text.
func narrower(s styles) int { return len(s.pad()) - 2 }

func TestAWrappedTurnErrorKeepsItsIndent(t *testing.T) {
	it := &conversation.Item{Kind: conversation.TurnEnd, Reason: "error", Errors: []string{"the server stopped during the turn", "boom"}}
	want := "✗ failed\n  the server stopped\n  during the turn\n  boom"
	for _, s := range []styles{plain, colored} {
		if got := ansi.Strip(s.render(it, 20+narrower(s))); got != iconic(s, want) {
			t.Errorf("got\n%s\nwant\n%s", got, iconic(s, want))
		}
	}
}

func TestArchivingShowsWhoArchivedItAndUnarchivingMakesItIdle(t *testing.T) {
	e := (&events{}).add("session-archived.v1", `{"sessionId":"s"}`, `{"actor":"user","client":"terminal"}`)
	c := project(e)
	if c.Status() != conversation.Archived {
		t.Errorf("status %s, want archived", c.Status())
	}
	e.add("session-unarchived.v1", `{"sessionId":"s"}`, `{"actor":"user","client":"terminal"}`)
	c = project(e)
	want := "· session archived by user (terminal)\n· session unarchived by user (terminal)"
	if got := transcript(c); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if c.Status() != conversation.Idle {
		t.Errorf("status %s, want idle", c.Status())
	}
}
