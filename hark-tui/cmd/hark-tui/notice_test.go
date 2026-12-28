package main

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-client/conversation"
)

const (
	someSession = "00000000-0000-7000-8000-000000000001"
	someTurn    = "00000000-0000-7000-8000-000000000002"
)

func turnEnded(reason, errors string) clienttest.Event {
	return clienttest.Event{Type: "turn-ended.v1", Metadata: `{"actor":"system","client":"none"}`, Data: `{"sessionId":"` + someSession + `","turnId":"` + someTurn + `","reason":"` + reason + `","errors":` + errors + `,"stopReason":"none","usage":{"inputTokens":0,"outputTokens":0,"cacheReadTokens":0,"cacheCreationTokens":0},"contextTokens":0,"runtimeCostUsd":"none","costUsd":0,"durationMs":5,"runtimeApiDurationMs":"none","apiDurationMs":0,"prompt":"received"}`}
}

func stoppedBy(eventType, actor string) clienttest.Event {
	return clienttest.Event{Type: eventType, Metadata: `{"actor":"` + actor + `","client":"terminal"}`, Data: `{"sessionId":"` + someSession + `"}`}
}

// The notices are what the server really sends, so a field added there fails here rather than showing raw JSON. Each
// names the subagent by its title, and reads as before when the title couldn't be learned.
func TestEveryNoticeTheServerSendsIsRecognised(t *testing.T) {
	server := clienttest.New(t, clienttest.Dir(t))
	for name, c := range map[string]struct {
		stored        clienttest.Event
		titled, plain string
	}{
		"completed":   {turnEnded("completed", `[]`), `Subagent "builder" turn finished`, "Subagent finished its turn"},
		"interrupted": {turnEnded("interrupted", `[]`), `Subagent "builder" turn interrupted`, "Subagent's turn was interrupted"},
		"error":       {turnEnded("error", `["boom","bang"]`), `Subagent "builder" turn failed: boom; bang`, "Subagent's turn failed: boom; bang"},
		"no errors":   {turnEnded("error", `[]`), `Subagent "builder" turn failed`, "Subagent's turn failed"},
		"killed":      {stoppedBy("session-killed.v1", "user"), `Subagent "builder" was killed by you`, "Subagent was killed by you"},
		"archived":    {stoppedBy("session-archived.v1", "session:"+someTurn), `Subagent "builder" was archived by session ` + someTurn, "Subagent was archived by session " + someTurn},
	} {
		text, err := server.NoticeText(c.stored)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		it := &conversation.Item{Kind: conversation.UserMessage, From: "session:" + someSession, Client: noticeClient, Text: text}
		for title, want := range map[string]string{"builder": c.titled, "": c.plain} {
			_, sentence, why := senderWords(it, title)
			got := sentence
			if why != "" {
				got += ": " + why
			}
			if _, ok := notice(it, title); !ok || got != want {
				t.Errorf("%s titled %q: %s gave %q (recognised %v), want %q", name, title, text, got, ok, want)
			}
		}
	}
}

func TestANoticeNamesItsSubagentOnceItsTitleIsKnown(t *testing.T) {
	notice := func(from string) client.Event {
		return client.Event{Event: api.Event{Position: 1, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"m1","from":"session:` + from + `","text":"{\"type\":\"turn-ended.v1\",\"reason\":\"completed\",\"errors\":[]}"}`), Metadata: jsontext.Value(`{"client":"notify"}`)}}
	}
	m := testModel(t, &fakeAPI{titles: map[string]string{"abc": "builder"}})
	m.events(notice("abc"))
	if !m.asked["abc"] || !strings.Contains(m.snapshot, "Subagent finished its turn") {
		t.Errorf("before the lookup (asked %v):\n%s", m.asked, m.snapshot)
	}
	m.Update(m.lookUp("abc")())
	if !strings.Contains(m.snapshot, `Subagent "builder" turn finished`) {
		t.Errorf("after the lookup:\n%s", m.snapshot)
	}

	m = testModel(t, &fakeAPI{})
	m.events(notice("gone"))
	if msg := m.lookUp("gone")(); msg != nil {
		t.Errorf("a failed lookup gave %#v", msg)
	}
	if !strings.Contains(m.snapshot, "Subagent finished its turn") || strings.Contains(m.snapshot, "gone") {
		t.Errorf("after a failed lookup:\n%s", m.snapshot)
	}
}

func TestAMessageFromASessionIsHeadedByItsTitleOrItsID(t *testing.T) {
	for _, c := range []struct{ from, title, want string }{
		{"session:abc", "Move to new repo", `Session "Move to new repo": hi`},
		{"session:abc", "", "Session abc: hi"},
		{"system", "", "system: hi"},
		{"schedule:job:check-passed", "", "Schedule job: check passed: hi"},
	} {
		it := &conversation.Item{Kind: conversation.UserMessage, From: c.from, Text: "hi"}
		if got := senderText(it, c.title); got != c.want {
			t.Errorf("from %q titled %q: got %q, want %q", c.from, c.title, got, c.want)
		}
	}
}
