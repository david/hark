package loop

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"hark/core"
	"hark/events"
	"hark/harktest"
	"hark/harktest/storetest"
	"hark/runtimes"
)

func startFlushing(t *testing.T, store *core.EventStore, flush time.Duration, turn func(context.Context, runtimes.TurnInput, chan<- runtimes.Event)) {
	t.Helper()
	m := Start(t.Context(), Config{
		Store:     store,
		Runtimes:  map[events.RuntimeName]runtimes.Runtime{storetest.Must(events.ParseRuntimeName("scripted")): fakeRuntime{turn: turn}},
		NewID:     harktest.IDs(),
		Now:       time.Now,
		Log:       slog.New(slog.DiscardHandler),
		TextFlush: flush,
	})
	t.Cleanup(m.Stop)
}

func streaming(deltas int, every time.Duration, complete bool) func(context.Context, runtimes.TurnInput, chan<- runtimes.Event) {
	return func(ctx context.Context, _ runtimes.TurnInput, out chan<- runtimes.Event) {
		for i := range deltas {
			out <- runtimes.Event{Type: runtimes.TextDelta, CallID: "call-1", Kind: runtimes.KindText, Text: string(rune('a' + i%26))}
			if i == deltas/2 {
				out <- runtimes.Event{Type: runtimes.BlockEnded, CallID: "call-1"}
			}
			time.Sleep(every)
		}
		if complete {
			out <- runtimes.Event{Type: runtimes.MessageCompleted, CallID: "call-1", RuntimeMessageID: "msg-1", Model: "m", StopReason: "end_turn"}
		}
		out <- runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn"}
	}
}

func TestDeltasAreAppendedAsFewTextEventsThatAddUpToTheReply(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	startFlushing(t, store, 50*time.Millisecond, streaming(200, time.Millisecond, true))
	message(t, store, 1)

	await(t, store, "turn-ended.v1", 1)

	var text strings.Builder
	var types []string
	for _, e := range storetest.Saved(t, store) {
		switch e.Type {
		case "assistant-text-appended.v1":
			text.WriteString(storetest.Must(core.Decode[events.AssistantTextAppended](e.Data)).Text.String())
		}
		types = append(types, e.Type)
	}
	var want strings.Builder
	for i := range 200 {
		want.WriteRune(rune('a' + i%26))
	}
	if text.String() != want.String() {
		t.Errorf("the reply is %q, want %q", text.String(), want.String())
	}
	pieces := strings.Count(strings.Join(types, " "), "assistant-text-appended")
	if pieces < 2 || pieces > 12 {
		t.Errorf("got %d text events for 200 deltas over about 200ms, want a handful", pieces)
	}
	if types[len(types)-2] != "assistant-message-completed.v1" {
		t.Errorf("got %v, want the completed message just before the turn's end", types)
	}
}

func TestAReplyCutOffBeforeItsCompletionKeepsItsTextWithNoCompletedEvent(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	startFlushing(t, store, time.Hour, streaming(3, 0, false))
	message(t, store, 1)

	await(t, store, "turn-ended.v1", 1)

	storetest.AssertSavedTypes(t, store, "session-created.v1", "message-received.v1", "turn-started.v1",
		"assistant-text-appended.v1", "assistant-text-appended.v1", "turn-ended.v1")
}
