package loop

import (
	"context"
	"strings"
	"testing"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

func TestATurnsEndSaysWhetherTheRuntimeSurelyReceivedItsMessages(t *testing.T) {
	failed := runner.Event{Type: runner.TurnResult, StopReason: "none", Errors: []string{"boom"}}
	for name, tc := range map[string]struct {
		sent []runner.Event
		want string
	}{
		"nothing at all":                    {nil, "unconfirmed"},
		"only a result the runtime made up": {[]runner.Event{failed}, "unconfirmed"},
		"a result":                          {[]runner.Event{{Type: runner.TurnResult, StopReason: "end_turn", Received: true}}, "received"},
		"text":                              {[]runner.Event{{Type: runner.TextDelta, CallID: "1", Kind: runner.KindText, Text: "a"}, failed}, "received"},
		"thinking":                          {[]runner.Event{{Type: runner.TextDelta, CallID: "1", Kind: runner.KindThinking, Text: "a"}, failed}, "received"},
		"a completed message":               {[]runner.Event{{Type: runner.MessageCompleted, CallID: "1", RuntimeMessageID: "1", Model: "m", StopReason: "end_turn"}, failed}, "received"},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			start(t, store, func(_ context.Context, _ protocol.TurnInput, out chan<- runner.Event) {
				for _, e := range tc.sent {
					out <- e
				}
			})
			message(t, store, 1)
			if ended := string(await(t, store, "turn-ended.v1", 1)[0].Data); !strings.Contains(ended, `"prompt":"`+tc.want+`"`) {
				t.Errorf("got %s, want %s", ended, tc.want)
			}
		})
	}
}

func TestATurnCutOffByACrashCountsAsReceivedOnceTheRuntimeAnswered(t *testing.T) {
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000100"))
	first := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
	reply := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000002"))
	piece := storetest.Must(events.ParseTextPiece("a"))
	for name, tc := range map[string]struct {
		answer []core.Event
		want   string
	}{
		"nothing":             {nil, "unconfirmed"},
		"text":                {[]core.Event{events.AssistantTextAppended{SessionID: session, TurnID: turn, MessageID: reply, Text: piece}}, "received"},
		"thinking":            {[]core.Event{events.AssistantThinkingAppended{SessionID: session, TurnID: turn, MessageID: reply, Text: piece}}, "received"},
		"a completed message": {[]core.Event{events.AssistantMessageCompleted{SessionID: session, TurnID: turn, MessageID: reply, RuntimeMessageID: storetest.Must(events.ParseRuntimeMessageID("u")), Model: storetest.Must(events.ParseModelName("m")), Usage: events.NoUsage(), StopReason: events.NoStopReason()}}, "received"},
		"a command": {[]core.Event{events.ToolCallRequested{SessionID: session, TurnID: turn, ToolCallID: storetest.Must(events.ParseToolCallID("00000000-0000-7000-9000-000000000101")),
			Command: storetest.Must(events.ParseCommand("ls")), Description: storetest.Must(events.ParseDescription("List")), Env: storetest.Must(events.NewEnv(nil)), Stdin: events.NewText("")}}, "received"},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			message(t, store, 1)
			storetest.Given(t, store, events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{first}))})
			if tc.answer != nil {
				storetest.Given(t, store, tc.answer...)
			}
			start(t, store, replying)
			if ended := string(await(t, store, "turn-ended.v1", 1)[0].Data); !strings.Contains(ended, `"prompt":"`+tc.want+`"`) {
				t.Errorf("got %s, want %s", ended, tc.want)
			}
		})
	}
}
