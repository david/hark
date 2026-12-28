package events

import (
	"slices"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
)

func TestSubscribedEventsMatchATypeAndATurnEndsReason(t *testing.T) {
	failed := core.StoredEvent{Type: "turn-ended.v1", Data: []byte(`{"reason":"error"}`)}
	completed := core.StoredEvent{Type: "turn-ended.v1", Data: []byte(`{"reason":"completed"}`)}
	killed := core.StoredEvent{Type: "session-killed.v1", Data: []byte(`{}`)}
	clientEnded := core.StoredEvent{Type: "client:turn-ended", Data: []byte(`{"reason":"error"}`)}
	clientKilled := core.StoredEvent{Type: "client:session-killed", Data: []byte(`{}`)}
	for _, c := range []struct {
		events string
		event  core.StoredEvent
		want   bool
	}{
		{"turn-ended", completed, true},
		{"turn-ended:error", failed, true},
		{"turn-ended:error", completed, false},
		{"turn-ended:error,session-killed", killed, true},
		{"turn-ended", killed, false},
		{"turn-ended", clientEnded, false},
		{"turn-ended:error,session-killed", clientKilled, false},
	} {
		list, err := ParseSubscribedEvents(c.events)
		if err != nil {
			t.Fatal(err)
		}
		if got := list.Matches(c.event); got != c.want {
			t.Errorf("%s matching %s %s: got %v, want %v", c.events, c.event.Type, c.event.Data, got, c.want)
		}
	}
}

func TestSubscribedEventsRefuseStreamedEventsAndUnknownReasons(t *testing.T) {
	for _, raw := range []string{"assistant-text-appended", "turn-ended:done", "session-killed:user", "turn-ended.v1", "none", ""} {
		if _, err := ParseSubscribedEvents(raw); err == nil {
			t.Errorf("%q: got no error", raw)
		}
	}
}

const subscribed = `{"sessionId":"` + sessionID + `","subscriber":"` + parentID + `","events":["turn-ended:error","session-killed"]}`

func TestSubscribedRoundTripsAndIsTaggedWithItsSessionAndSubscriber(t *testing.T) {
	assertRoundTrip[Subscribed](t, subscribed)
	assertTags[Subscribed](t, subscribed, "session:"+sessionID, "subscriber:"+parentID)
}

func TestSubscribedRefusesAnEmptyOrUnknownList(t *testing.T) {
	assertLoadingRefused[Subscribed](t, subscribed,
		`["turn-ended:error","session-killed"]`, `[]`,
		`["turn-ended:error","session-killed"]`, `["message-received"]`,
		`["turn-ended:error","session-killed"]`, `null`,
		`"subscriber":"`+parentID+`"`, `"subscriber":"none"`,
	)
}

func TestANoticeHoldsOnlyWhatAParentActsOn(t *testing.T) {
	for _, c := range []struct {
		stored core.StoredEvent
		want   string
	}{
		{
			core.StoredEvent{Type: "turn-ended.v1", Metadata: []byte(`{"actor":"system","client":"none"}`), Data: []byte(`{"sessionId":"` + sessionID + `","turnId":"` + parentID + `","reason":"error","errors":["boom"],"stopReason":"none","usage":{"inputTokens":0,"outputTokens":0,"cacheReadTokens":0,"cacheCreationTokens":0},"contextTokens":0,"runtimeCostUsd":"none","costUsd":0,"durationMs":5,"runtimeApiDurationMs":"none","apiDurationMs":0,"prompt":"received"}`)},
			`{"type":"turn-ended.v1","reason":"error","errors":["boom"],"durationMs":5,"tokens":"none"}`,
		},
		{
			core.StoredEvent{Type: "turn-ended.v1", Metadata: []byte(`{"actor":"system","client":"none"}`), Data: []byte(`{"sessionId":"` + sessionID + `","turnId":"` + parentID + `","reason":"interrupted","errors":[],"stopReason":"none","usage":{"inputTokens":7000,"outputTokens":1633,"cacheReadTokens":90000,"cacheCreationTokens":797},"contextTokens":0,"runtimeCostUsd":"none","costUsd":0,"durationMs":79279,"runtimeApiDurationMs":"none","apiDurationMs":0,"prompt":"received"}`)},
			`{"type":"turn-ended.v1","reason":"interrupted","errors":[],"durationMs":79279,"tokens":{"in":7797,"out":1633}}`,
		},
		{
			core.StoredEvent{Type: "session-killed.v1", Metadata: []byte(`{"actor":"user","client":"terminal"}`), Data: []byte(`{"sessionId":"` + sessionID + `"}`)},
			`{"type":"session-killed.v1","by":"user"}`,
		},
		{
			core.StoredEvent{Type: "session-archived.v1", Metadata: []byte(`{"actor":"session:` + parentID + `","client":"none"}`), Data: []byte(`{"sessionId":"` + sessionID + `"}`)},
			`{"type":"session-archived.v1","by":"session:` + parentID + `"}`,
		},
	} {
		got, err := NoticeText(c.stored)
		if err != nil {
			t.Fatalf("%s: %v", c.stored.Type, err)
		}
		if got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
}

func TestEveryNoticeNameCanBeSubscribedTo(t *testing.T) {
	want := []string{"turn-ended", "turn-ended:completed", "turn-ended:interrupted", "turn-ended:error", "session-killed", "session-archived"}
	if got := notifierNames(); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

const unsubscribed = `{"sessionId":"` + sessionID + `","subscriber":"` + parentID + `"}`

func TestUnsubscribedRoundTripsAndIsTaggedWithItsSessionAndSubscriber(t *testing.T) {
	assertRoundTrip[Unsubscribed](t, unsubscribed)
	assertTags[Unsubscribed](t, unsubscribed, "session:"+sessionID, "subscriber:"+parentID)
	assertLoadingRefused[Unsubscribed](t, unsubscribed, `"subscriber":"`+parentID+`"`, `"subscriber":"none"`)
}
