package scripted

import (
	"context"
	"encoding/json/v2"
	"reflect"
	"testing"

	"hark/runtimes"
)

func TestAScriptIsTurnsSeparatedByDashLinesWithOneStepPerLine(t *testing.T) {
	turns, err := parse("reply one\n\nreply two\n---\nfail boom\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []turn{{{kind: "reply", text: "one"}, {kind: "reply", text: "two"}}, {{kind: "fail", text: "boom"}}}
	if !reflect.DeepEqual(turns, want) {
		t.Errorf("got %+v, want %+v", turns, want)
	}
}

func TestMalformedScriptsAreRefusedWithTheirLine(t *testing.T) {
	for script, want := range map[string]string{
		"":                                      "script line 1: turn 1 has no steps",
		"reply a\n---\n":                        "script line 2: turn 2 has no steps",
		"reply\n":                               "script line 1: reply needs text",
		"reply a\n---\n---\nfail b":             "script line 3: turn 2 has no steps",
		"reply a\nbash {\"command\":\"pwd\"}\n": "script line 2: bash needs a description",
		"bash {\"command\":\"pwd\",\"description\":\"   \"}\n":              "script line 1: bash needs a description",
		"bash {\"command\":\" \",\"description\":\"Show the directory\"}\n": "script line 1: bash needs a command",
	} {
		if err := Check(script); err == nil || err.Error() != want {
			t.Errorf("Check(%q) = %v, want %q", script, err, want)
		}
	}
}

func TestTurnNRunsBlockNAndStreamsEachReplyWithFakeUsage(t *testing.T) {
	session := open(t, "reply one\n---\nreply two\nreply three\n")

	got := collect(t, session, 2)

	if len(got) != 5 || got[0].Text != "two" || got[0].CallID != "scripted-1" || got[2].Text != "three" || got[3].RuntimeMessageID != "scripted-2" {
		t.Fatalf("got %+v", got)
	}
	completed := got[3]
	if completed.Type != runtimes.MessageCompleted || completed.Usage != fakeUsage || completed.StopReason != "end_turn" || completed.Model != "scripted" {
		t.Errorf("got %+v", completed)
	}
	result := got[4]
	if result.Type != runtimes.TurnResult || *result.RuntimeCostUSD != 0.02 || *result.RuntimeAPIDurationMs != 200 || result.StopReason != "end_turn" {
		t.Errorf("got %+v", result)
	}
	result = collect(t, session, 2)[4]
	if *result.RuntimeCostUSD != 0.04 || *result.RuntimeAPIDurationMs != 400 {
		t.Errorf("the second run's totals are %v and %v, want running totals", *result.RuntimeCostUSD, *result.RuntimeAPIDurationMs)
	}
}

func TestATurnPastTheScriptIsAnError(t *testing.T) {
	session := open(t, "reply one\n")
	if _, err := session.Turn(t.Context(), runtimes.TurnInput{TurnNumber: 2}); err == nil || err.Error() != "the script has no turn 2" {
		t.Errorf("got %v", err)
	}
}

func open(t *testing.T, script string) runtimes.Session {
	t.Helper()
	session, err := Runtime{}.Open(context.Background(), runtimes.SessionSpec{Model: "scripted", Options: []byte(`{"script":` + quote(script) + `}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func collect(t *testing.T, session runtimes.Session, turn int) []runtimes.Event {
	t.Helper()
	stream, err := session.Turn(t.Context(), runtimes.TurnInput{TurnNumber: turn})
	if err != nil {
		t.Fatal(err)
	}
	var got []runtimes.Event
	for event := range stream {
		got = append(got, event)
	}
	return got
}

func quote(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}
