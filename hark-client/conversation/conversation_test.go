package conversation

import (
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"testing"
	"time"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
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

func project(e *events) *Conversation {
	c := New()
	for _, event := range e.list {
		c.Apply(event)
	}
	return c
}

func TestAnEventAtOrBeforeTheLastOneIsIgnored(t *testing.T) {
	e := (&events{}).add("message-received.v1", `{"messageId":"m1","from":"user","text":"once"}`)
	c := project(e)
	revision := c.Revision()
	c.Apply(e.list[0])
	if len(c.Items()) != 1 || c.Revision() != revision || c.Last() != 1 {
		t.Errorf("applying an old event again changed the conversation: %d items, revision %d, last %d", len(c.Items()), c.Revision(), c.Last())
	}
}

func TestATransientEventChangesNothing(t *testing.T) {
	c := project((&events{}).add("message-received.v1", `{"messageId":"m1","from":"user","text":"once"}`))
	revision := c.Revision()
	c.Apply(client.Event{Event: api.Event{Type: "rate-limit-observed.v1", Data: jsontext.Value(`{"sessionId":"s","windows":[]}`)}})
	if len(c.Items()) != 1 || c.Revision() != revision || c.Last() != 1 {
		t.Errorf("a transient event changed the conversation: %d items, revision %d, last %d", len(c.Items()), c.Revision(), c.Last())
	}
}

func TestAClientEventAddsNothingToTheConversation(t *testing.T) {
	e := (&events{}).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"one"}`).
		add("client:message-received", `{"sessionId":"s","payload":{"messageId":"m2","from":"user","text":"two"}}`)
	c := project(e)
	if len(c.Items()) != 1 || c.Items()[0].MessageID != "m1" || len(c.Queued()) != 0 || c.Received("m2") || c.Last() != 2 {
		t.Errorf("got items %v, queued %v, last %d; want only m1, and last 2", c.Items(), c.Queued(), c.Last())
	}
}

func TestAMessageWaitsInTheQueueUntilATurnTakesIt(t *testing.T) {
	e := (&events{}).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"one"}`).
		add("turn-started.v1", `{"messageIds":["m1"]}`).
		add("message-received.v1", `{"messageId":"m2","from":"session:abc","text":"two"}`)
	c := project(e)
	if len(c.Items()) != 1 || len(c.Queued()) != 1 || !c.Queued()[0].Queued || !c.Received("m2") {
		t.Fatalf("m2 isn't queued: items %v, queued %v", c.Items(), c.Queued())
	}
	e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`).add("turn-started.v1", `{"messageIds":["m2"]}`)
	c = project(e)
	if len(c.Queued()) != 0 || c.Items()[len(c.Items())-1].MessageID != "m2" || c.Items()[len(c.Items())-1].Queued {
		t.Errorf("m2 didn't leave the queue when its turn started: items %v, queued %v", c.Items(), c.Queued())
	}
}

func TestACallRunningWhenTheSessionIsKilledIsDoneButUnfinished(t *testing.T) {
	e := (&events{}).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Sleep"}`).
		add("session-killed.v1", `{"sessionId":"s"}`, `{"actor":"session:p1"}`)
	c := project(e)
	if call := c.Items()[0]; !call.Done || !call.Unfinished {
		t.Errorf("call: done %v, unfinished %v", call.Done, call.Unfinished)
	}
	if notice := c.Items()[1]; notice.Kind != Notice || notice.Text != "session killed by session p1" {
		t.Errorf("notice: %+v", notice)
	}
	if c.Status() != Killed || c.Working() {
		t.Errorf("status %s, working %v", c.Status(), c.Working())
	}
}

func TestASessionArchivedDuringItsTurnStaysArchivedWhenTheTurnEnds(t *testing.T) {
	e := (&events{}).
		add("turn-started.v1", `{"turnId":"t1","messageIds":["m1"]}`).
		add("session-archived.v1", `{"sessionId":"s"}`, `{"actor":"session:s","client":"none"}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	if c := project(e); c.Status() != Archived {
		t.Errorf("status %s, want archived", c.Status())
	}
}

func TestAKilledSessionStaysKilledThroughArchiveAndUnarchive(t *testing.T) {
	e := (&events{}).
		add("session-killed.v1", `{"sessionId":"s"}`).
		add("session-archived.v1", `{"sessionId":"s"}`).
		add("session-unarchived.v1", `{"sessionId":"s"}`)
	if c := project(e); c.Status() != Killed {
		t.Errorf("status %s, want killed", c.Status())
	}
}

func items(c *Conversation) (lines []string) {
	for _, it := range c.Items() {
		switch it.Kind {
		case BashCall:
			lines = append(lines, fmt.Sprintf("call %d", it.Folded))
		case TurnEnd:
			lines = append(lines, it.Reason)
		default:
			lines = append(lines, it.Text)
		}
	}
	return lines
}

const (
	compact    = `","command":["hark-claude-compact","s"]}`
	handedOver = `{"upTo":3,"content":{"runtimeSessionId":"r"}}`
)

func TestACommandThatCompactsShowsAsACompactionOnceItStarts(t *testing.T) {
	ended := func(id, exit, reason, stderr string) string {
		return fmt.Sprintf(`{"runId":%q,"exitCode":%s,"error":%q,"stdout":"","stderr":%q}`, id, exit, reason, stderr)
	}
	started := []string{"compacting context"}
	for name, tc := range map[string]struct {
		then func(*events)
		want []string
	}{
		"requested": {func(*events) {}, nil},
		"started":   {func(e *events) { e.add("run-started.v1", `{"runId":"r1"}`) }, started},
		"it worked": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("context-replaced.v1", handedOver).add("run-ended.v1", ended("r1", "0", "none", ""))
		}, append(started, "context compacted")},
		"it failed": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("run-ended.v1", ended("r1", "1", "none", "error: claude exited:\n  boom\n"))
		}, append(started, "compaction failed: claude exited: boom")},
		"no reason": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("run-ended.v1", ended("r1", "2", "none", ""))
		}, append(started, "compaction failed: exit code 2")},
		"stopped": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("run-ended.v1", ended("r1", `"none"`, "the server stopped", ""))
		}, append(started, "compaction failed: the server stopped")},
		"not there": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("run-ended.v1", ended("r1", "127", "none", "bash: not found"))
		}, append(started, "compaction failed: hark-claude-compact isn't installed next to hark on the server's machine")},
		"never ran": {func(e *events) { e.add("run-ended.v1", ended("r1", `"none"`, "the command never started", "")) }, []string{"compaction failed: the command never started"}},
		"a replaced context meanwhile": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("context-replaced.v1", `{"upTo":3,"content":{"text":"SUMMARY"}}`)
		}, append(started, "context replaced")},
		"handed over by anything else": {func(e *events) { e.add("context-replaced.v1", handedOver) }, []string{"context replaced"}},
		"two at once": {func(e *events) {
			e.add("run-requested.v1", `{"runId":"r2`+compact).add("run-started.v1", `{"runId":"r1"}`).add("run-started.v1", `{"runId":"r2"}`).
				add("run-ended.v1", ended("r2", "1", "none", "error: session s is already being compacted")).add("context-replaced.v1", handedOver)
		}, append(started, "compaction failed: session s is already being compacted", "context compacted")},
		"a fork made meanwhile": {func(e *events) {
			e.add("run-started.v1", `{"runId":"r1"}`).add("session-created.v1", `{"cwd":"/w","forkedFrom":{"sessionId":"a","position":1}}`)
		}, []string{"forked here from session a"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := (&events{}).add("run-requested.v1", `{"runId":"r1`+compact)
			tc.then(e)
			c := project(e)
			if got := items(c); !slices.Equal(got, tc.want) || len(c.Queued()) != 0 {
				t.Errorf("got %q and %d queued, want %q", got, len(c.Queued()), tc.want)
			}
		})
	}
}

func TestAContextReplacedDuringATurnShowsAfterItAndOtherwiseAtOnce(t *testing.T) {
	e := (&events{}).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("context-replaced.v1", `{"upTo":1,"content":{"text":"SUMMARY"}}`).
		add("assistant-text-appended.v1", `{"messageId":"a1","text":"done"}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	want := []string{"done", "completed", "context replaced"}
	if got := items(project(e)); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	e.add("context-replaced.v1", `{"upTo":4,"content":{"text":"SUMMARY"}}`)
	if got := items(project(e)); !slices.Equal(got, append(want, "context replaced")) {
		t.Errorf("between turns: got %q", got)
	}
}

func TestACommandShowsWaitingRunningAndHowItEnded(t *testing.T) {
	e := (&events{}).add("run-requested.v1", `{"runId":"r1","command":["make","the  report"]}`)
	check := func(step string, want, queued []string) {
		t.Helper()
		c := project(e)
		var below []string
		for _, it := range c.Queued() {
			below = append(below, it.Text)
		}
		if got := items(c); !slices.Equal(got, want) || !slices.Equal(below, queued) {
			t.Errorf("%s: got %q and below it %q, want %q and %q", step, got, below, want, queued)
		}
	}
	check("requested", []string{"command waiting: make the report"}, nil)
	e.add("run-started.v1", `{"runId":"r1"}`)
	check("started", []string{"command running: make the report"}, nil)

	e.add("turn-started.v1", `{"messageIds":[]}`).
		add("assistant-text-appended.v1", `{"messageId":"a1","text":"Let me "}`).
		add("run-requested.v1", `{"runId":"r2","command":["false"]}`).
		add("run-requested.v1", `{"runId":"r3","command":["sleep","60"]}`).
		add("run-ended.v1", `{"runId":"r1","exitCode":0,"error":"none","stdout":"","stderr":"a warning"}`).
		add("assistant-text-appended.v1", `{"messageId":"a1","text":"look."}`)
	check("during a turn", []string{"command done: make the report", "Let me look."}, []string{"command waiting: false", "command waiting: sleep 60"})

	e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`).
		add("run-started.v1", `{"runId":"r2"}`).
		add("run-started.v1", `{"runId":"r3"}`).
		add("run-ended.v1", `{"runId":"r2","exitCode":1,"error":"none","stdout":"","stderr":"no\n luck\n"}`).
		add("run-ended.v1", `{"runId":"r3","exitCode":"none","error":"it was stopped","stdout":"","stderr":""}`)
	check("after it", []string{"command done: make the report", "Let me look.", "completed", "command failed: false: exit code 1 no luck", "command failed: sleep 60: it was stopped"}, nil)
}

func TestARunWhoseExitCodeIsMissingFailed(t *testing.T) {
	for command, want := range map[string]string{
		`"make"`:                     "command failed: make: exit code unknown oops",
		`"hark-claude-compact","s1"`: "compaction failed: oops",
	} {
		for _, exitCode := range []string{``, `"exitCode":null,`, `"exitCode":"0",`} {
			e := (&events{}).
				add("run-requested.v1", `{"runId":"r1","command":[`+command+`]}`).
				add("run-ended.v1", `{"runId":"r1",`+exitCode+`"error":"none","stdout":"","stderr":"oops"}`)
			if got := items(project(e)); !slices.Equal(got, []string{want}) {
				t.Errorf("%q with %q: got %q, want %q", command, exitCode, got, want)
			}
		}
	}
}

func TestAForkShowsNoCommandOfItsOriginalAsUnfinished(t *testing.T) {
	e := (&events{}).
		add("run-requested.v1", `{"runId":"r1","command":["true"]}`).
		add("run-ended.v1", `{"runId":"r1","exitCode":0,"error":"none","stdout":"","stderr":""}`).
		add("run-requested.v1", `{"runId":"r2","command":["sleep","60"]}`).
		add("run-started.v1", `{"runId":"r2"}`).
		add("turn-started.v1", `{"messageIds":[]}`).
		add("run-requested.v1", `{"runId":"r3","command":["hark","session","fork"]}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[]}`).
		add("session-created.v1", `{"cwd":"/w","forkedFrom":{"sessionId":"a","position":1}}`)
	want := []string{"command done: true", "completed", "forked here from session a"}
	if got := items(project(e)); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestACompactionThatEndsDuringATurnShowsAfterItWithoutSplittingIt(t *testing.T) {
	for name, end := range map[string]struct{ event, data, line string }{
		"handed over": {"context-replaced.v1", handedOver, "context compacted"},
		"run failed":  {"run-ended.v1", `{"runId":"r1","exitCode":1,"error":"none","stdout":"","stderr":"error: boom\n"}`, "compaction failed: boom"},
	} {
		t.Run(name, func(t *testing.T) {
			e := (&events{}).
				add("run-requested.v1", `{"runId":"r1`+compact).
				add("run-started.v1", `{"runId":"r1"}`).
				add("message-received.v1", `{"messageId":"m1","from":"user","text":"one"}`).
				add("turn-started.v1", `{"messageIds":["m1"]}`).
				add("assistant-text-appended.v1", `{"messageId":"a1","text":"Let me "}`).
				add(end.event, end.data).
				add("assistant-text-appended.v1", `{"messageId":"a1","text":"look."}`).
				add("tool-call-requested.v1", `{"toolCallId":"c1"}`).
				add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0}`).
				add("tool-call-requested.v1", `{"toolCallId":"c2"}`).
				add("tool-call-completed.v1", `{"toolCallId":"c2","exitCode":0}`)
			want := []string{"compacting context", "one", "Let me look.", "call 0", "call 0"}
			if got := items(project(e)); !slices.Equal(got, want) {
				t.Errorf("during the turn: %q, want %q", got, want)
			}
			e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
			want = []string{"compacting context", "one", "Let me look.", "call 2", "call 0", "completed", end.line}
			if got := items(project(e)); !slices.Equal(got, want) {
				t.Errorf("after it: %q, want %q", got, want)
			}
		})
	}
}

func TestAMessageKeepsItsImageReferences(t *testing.T) {
	for dimensions, want := range map[string]api.Dimensions{
		`,"dimensions":{"width":40,"height":30}`:              {Width: 40, Height: 30},
		`,"dimensions":{"width":40,"height":30,"frames":2}`:   {Width: 40, Height: 30},
		`,"dimensions":"unknown"`:                             {},
		`,"dimensions":["a later server's own idea of them"]`: {},
		``: {},
	} {
		c := project((&events{}).add("message-received.v1", `{"messageId":"m1","from":"user","text":"see [image 2]","images":[{"number":2,"id":"abc","mediaType":"image/png","size":11`+dimensions+`}]}`))
		got := c.Items()[0].Images
		if len(got) != 1 || got[0].Number != 2 || got[0].ID != "abc" || got[0].Dimensions.Value != want {
			t.Errorf("%s: got %+v, want %+v", dimensions, got, want)
		}
	}
}

func TestAMessageKeepsWhenTheServerReceivedIt(t *testing.T) {
	c := New()
	at := time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)
	c.Apply(client.Event{Event: api.Event{Position: 1, Type: "turn-started.v1", RecordedAt: "2026-12-22T14:00:00Z", Data: jsontext.Value(`{"messageIds":[]}`)}})
	c.Apply(client.Event{Event: api.Event{Position: 2, Type: "message-received.v1", RecordedAt: "2026-12-22T14:05:00Z", Data: jsontext.Value(`{"messageId":"m1","from":"user","text":"hi"}`)}})
	if q := c.Queued(); len(q) != 1 || !q[0].At.Equal(at) {
		t.Fatalf("queued: got %+v", q)
	}
	c.Apply(client.Event{Event: api.Event{Position: 3, Type: "turn-ended.v1", RecordedAt: "2026-12-22T14:06:00Z", Data: jsontext.Value(`{"reason":"completed","errors":[]}`)}})
	c.Apply(client.Event{Event: api.Event{Position: 4, Type: "turn-started.v1", RecordedAt: "2026-12-22T14:07:00Z", Data: jsontext.Value(`{"messageIds":["m1"]}`)}})
	items := c.Items()
	if last := items[len(items)-1]; last.Kind != UserMessage || last.Queued || !last.At.Equal(at) {
		t.Errorf("after its turn started: got %+v", last)
	}
}

func TestATurnsEndKeepsWhenItEnded(t *testing.T) {
	for _, reason := range []string{"completed", "interrupted", "error"} {
		c := New()
		c.Apply(client.Event{Event: api.Event{Position: 1, Type: "turn-ended.v1", RecordedAt: "2026-12-22T14:05:00Z", Data: jsontext.Value(`{"reason":"` + reason + `","errors":[]}`)}})
		if items := c.Items(); len(items) != 1 || !items[0].At.Equal(time.Date(2026, 12, 22, 14, 5, 0, 0, time.UTC)) {
			t.Errorf("%s: got %+v", reason, items)
		}
	}
}

func TestAForkShowsWhereItBeganAndNothingOfItsOriginalIsUnfinishedInIt(t *testing.T) {
	forkOf := func(id string) string { return `{"cwd":"/w","forkedFrom":{"sessionId":"` + id + `","position":1}}` }
	e := (&events{}).
		add("session-created.v1", `{"cwd":"/w","forkedFrom":"none"}`).
		add("context-window-reported.v1", `{"contextWindow":1000}`).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"one"}`).
		add("turn-started.v1", `{"messageIds":["m1"]}`).
		add("turn-ended.v1", `{"reason":"completed","contextTokens":400}`).
		add("run-requested.v1", `{"runId":"r1`+compact).
		add("run-started.v1", `{"runId":"r1"}`).
		add("session-created.v1", forkOf("a")).
		add("message-received.v1", `{"messageId":"m2","from":"user","text":"two"}`).
		add("turn-started.v1", `{"messageIds":["m2"]}`).
		add("tool-call-requested.v1", `{"toolCallId":"t","description":"Wait"}`).
		add("message-received.v1", `{"messageId":"m3","from":"user","text":"queued"}`).
		add("session-created.v1", forkOf("b"))
	c := project(e)
	want := []string{"one", "completed", "forked here from session a", "two", "call 0", "forked here from session b"}
	if got := items(c); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if c.Status() != Idle || c.Working() || len(c.Queued()) != 0 || !c.Items()[4].Unfinished {
		t.Errorf("status %s, working %v, %d queued, want an idle fork", c.Status(), c.Working(), len(c.Queued()))
	}
	if left := c.ContextLeft(); left != 60 {
		t.Errorf("%d%% of the context left, want 60, as in the original", left)
	}
}

func TestAFoldedRunHasTheTotalsOfItsCallsThatEnded(t *testing.T) {
	const output = `,"stdout":"1234567890123456789012"}`
	e := (&events{}).
		add("turn-started.v1", `{"messageIds":[]}`).
		timed(1, "tool-call-requested.v1", `{"toolCallId":"c1"}`).
		timed(2, "tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0`+output).
		timed(3, "tool-call-requested.v1", `{"toolCallId":"c2"}`).
		timed(5, "tool-call-completed.v1", `{"toolCallId":"c2","exitCode":1`+output).
		timed(5, "tool-call-requested.v1", `{"toolCallId":"c3"}`).
		timed(5, "tool-call-requested.v1", `{"toolCallId":"c4"}`)
	c := project(e)
	head := calls(c)[0]
	if head.Totals != (Totals{}) {
		t.Errorf("totals before the run folded: %+v", head.Totals)
	}
	check := func(when string, want Totals) {
		t.Helper()
		version := head.Version
		c.Apply(e.list[len(e.list)-1])
		if head.Folded != 4 || head.Totals != want || head.Version == version {
			t.Errorf("%s: got %+v in version %d after %d, want %+v in a new one", when, head.Totals, head.Version, version, want)
		}
		if head.Cost != (Cost{time.Second, 10}) {
			t.Errorf("%s: the first call's own cost became %+v", when, head.Cost)
		}
	}
	e.add("assistant-text-appended.v1", `{"messageId":"a1","text":"done"}`)
	check("folded", Totals{Ended: 2, Cost: Cost{3 * time.Second, 20}})
	e.timed(9, "tool-call-completed.v1", `{"toolCallId":"c3","exitCode":0`+output)
	check("a call ended later", Totals{Ended: 3, Cost: Cost{7 * time.Second, 30}})
	e.add("turn-ended.v1", `{"reason":"interrupted","errors":[]}`)
	check("a call never ended", Totals{Ended: 4, Cost: Cost{7 * time.Second, 30}})
}
