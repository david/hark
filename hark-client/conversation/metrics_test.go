package conversation

import (
	"encoding/json/jsontext"
	"testing"
	"time"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// timed adds an event recorded the given seconds after the epoch.
func (e *events) timed(seconds float64, typ, data string, metadata ...string) *events {
	e.add(typ, data, metadata...)
	recorded := epoch.Add(time.Duration(seconds * float64(time.Second)))
	e.list[len(e.list)-1].RecordedAt = recorded.Format("2006-01-02T15:04:05.000Z")
	return e
}

func lastEnd(t *testing.T, c *Conversation) Metrics {
	t.Helper()
	for i := len(c.Items()) - 1; i >= 0; i-- {
		if it := c.Items()[i]; it.Kind == TurnEnd {
			return it.Metrics
		}
	}
	t.Fatal("no turn end")
	return Metrics{}
}

const usage = `"usage":{"inputTokens":100,"outputTokens":400,"cacheReadTokens":1000,"cacheCreationTokens":50}`

func TestATurnsMetricsCountItsTimeFromWhenItsMessageWasSentAndItsCommandsOnce(t *testing.T) {
	e := (&events{}).
		timed(0, "message-received.v1", `{"messageId":"m1","from":"user","text":"go"}`).
		timed(1, "turn-started.v1", `{"messageIds":["m1"]}`).
		timed(5, "tool-call-requested.v1", `{"toolCallId":"c1","description":"a"}`).
		timed(10, "tool-call-requested.v1", `{"toolCallId":"c2","description":"b"}`).
		timed(20, "tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0}`).
		timed(35, "tool-call-completed.v1", `{"toolCallId":"c2","exitCode":0}`).
		timed(40, "turn-ended.v1", `{"reason":"completed","errors":[],`+usage+`,"contextTokens":1150}`)
	got := lastEnd(t, project(e))
	want := Metrics{Elapsed: 40 * time.Second, Commands: 30 * time.Second, In: 150, Out: 400}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAQueuedMessagesTurnCountsFromWhenItBegan(t *testing.T) {
	e := (&events{}).
		timed(0, "message-received.v1", `{"messageId":"m1","from":"user","text":"one"}`).
		timed(0, "turn-started.v1", `{"messageIds":["m1"]}`).
		timed(2, "message-received.v1", `{"messageId":"m2","from":"user","text":"two"}`).
		timed(10, "turn-ended.v1", `{"reason":"completed","errors":[],`+usage+`,"contextTokens":1}`).
		timed(11, "turn-started.v1", `{"messageIds":["m2"]}`).
		timed(14, "tool-call-requested.v1", `{"toolCallId":"c1","description":"a"}`).
		timed(17, "turn-ended.v1", `{"reason":"interrupted","errors":[],`+usage+`,"contextTokens":1}`)
	got := lastEnd(t, project(e))
	if got.Elapsed != 6*time.Second || got.Commands != 3*time.Second {
		t.Errorf("got %+v, want 6s elapsed with 3s of a command still running at the end", got)
	}
}

func TestATurnWithoutTimesHasNoElapsedTime(t *testing.T) {
	e := (&events{}).add("turn-started.v1", `{"messageIds":[]}`).add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	if got := lastEnd(t, project(e)); got != (Metrics{}) {
		t.Errorf("got %+v, want none", got)
	}
}

func TestTheContextLeftIsTheLastTurnsShareOfTheWindow(t *testing.T) {
	c := New()
	position := int64(0)
	apply := func(typ, data string) {
		position++
		c.Apply(client.Event{Event: api.Event{Position: position, Type: typ, Data: jsontext.Value(data), Metadata: jsontext.Value(`{"actor":"system"}`)}})
	}
	check := func(want int, when string) {
		t.Helper()
		if got := c.ContextLeft(); got != want {
			t.Errorf("%s: got %d%% left, want %d%%", when, got, want)
		}
	}
	check(100, "a new session")
	apply("turn-started.v1", `{"messageIds":[]}`)
	apply("turn-ended.v1", `{"reason":"completed","errors":[],"contextTokens":100000}`)
	check(100, "no window known")
	revision := c.Revision()
	apply("context-window-reported.v1", `{"contextWindow":1000000}`)
	if c.Revision() != revision {
		t.Error("a reported window counted as news")
	}
	apply("turn-ended.v1", `{"reason":"completed","errors":[],"contextTokens":100000}`)
	check(90, "100k of 1M")
	apply("turn-ended.v1", `{"reason":"completed","errors":[],"contextTokens":754000}`)
	check(25, "754k of 1M, rounded")
	apply("context-replaced.v1", `{}`)
	check(25, "compacted, before the next turn ends")
	apply("turn-ended.v1", `{"reason":"error","errors":["boom"],"contextTokens":0}`)
	check(25, "a failed turn with no request")
	apply("turn-ended.v1", `{"reason":"completed","errors":[],"contextTokens":40000}`)
	check(96, "after the compaction")
	apply("turn-ended.v1", `{"reason":"completed","errors":[],"contextTokens":1200000}`)
	check(0, "over the window")
}

func calls(c *Conversation) (out []*Item) {
	for _, it := range c.Items() {
		if it.Kind == BashCall {
			out = append(out, it)
		}
	}
	return out
}

func TestACallsCostIsItsTimeAndAnEstimateOfTheTokensOfAllThatWasSentAndReceived(t *testing.T) {
	const request = `{"toolCallId":"c1","command":"12345","description":"1234","env":{"AB":"é2"},"stdin":"123"}`
	e := (&events{}).timed(1, "tool-call-requested.v1", request)
	if got := calls(project(e))[0].Cost; got != (Cost{}) {
		t.Errorf("a running call costs %+v", got)
	}
	e.timed(2.25, "tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"1234","stderr":"12"}`)
	if got, want := calls(project(e))[0].Cost, (Cost{1250 * time.Millisecond, 10}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestACallsTimeIsUnknownWithoutTimesAndNeverZeroWithThem(t *testing.T) {
	const requested, completed = `{"toolCallId":"c1"}`, `{"toolCallId":"c1","exitCode":0}`
	for name, c := range map[string]struct {
		e    *events
		want time.Duration
	}{
		"no times":             {(&events{}).add("tool-call-requested.v1", requested).add("tool-call-completed.v1", completed), 0},
		"in one millisecond":   {(&events{}).timed(1, "tool-call-requested.v1", requested).timed(1, "tool-call-completed.v1", completed), time.Millisecond},
		"a clock that is back": {(&events{}).timed(2, "tool-call-requested.v1", requested).timed(1, "tool-call-completed.v1", completed), 0},
	} {
		if got := calls(project(c.e))[0].Cost.Time; got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}
