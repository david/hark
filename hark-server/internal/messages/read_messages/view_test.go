package read_messages

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const (
	originalID = "00000000-0000-7000-8000-000000000001"
	forkID     = "00000000-0000-7000-8000-000000000002"
)

var (
	original = storetest.Must(events.ParseSessionID(originalID))
	fork     = storetest.Must(events.ParseSessionID(forkID))
)

func message(n int) events.MessageID {
	return storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", n)))
}

func turn(n int) events.TurnID {
	return storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-a000-%012d", n)))
}

// answered is a turn on message n that got a reply, and failed after it if asked to.
func answered(session events.SessionID, n int, failed bool) []core.Event {
	happened := storetest.Turn(session, turn(n), message(n))
	reply := events.AssistantTextAppended{SessionID: session, TurnID: turn(n), MessageID: message(100 + n), Text: storetest.Must(events.ParseTextPiece(fmt.Sprintf("reply %d", n)))}
	if failed {
		end := storetest.TurnEnded(session, turn(n))
		end.Reason, end.Errors = events.TurnFailed, storetest.Must(events.NewErrorList(fmt.Sprintf("error %d", n)))
		happened[1] = end
	}
	return []core.Event{storetest.MessageReceived(session, message(n), fmt.Sprintf("message %d", n)), happened[0], reply, happened[1]}
}

func TestAForksMessagesStartWithThoseItInheritedAndItsLastReplyIsItsOwn(t *testing.T) {
	for name, failed := range map[string]bool{"after a reply": false, "after a failed turn": true} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(originalID))
			storetest.Given(t, store, answered(original, 1, failed)...)
			storetest.Given(t, store, storetest.MessageReceived(original, message(2), "waiting"))
			storetest.Given(t, store, storetest.SessionForked(forkID, original, int64(len(storetest.Saved(t, store)))))

			if last, err := Last(t.Context(), store, fork); !errors.As(err, &ErrNoReply{}) {
				t.Errorf("before its first turn: got %+v, %v; want ErrNoReply", last, err)
			}
			storetest.Given(t, store, answered(fork, 3, false)...)
			if last, err := Last(t.Context(), store, fork); err != nil || last.Text != "reply 3" {
				t.Errorf("got %+v, %v; want reply 3", last, err)
			}
			got := read(t, store, fork)
			want := []string{"user message 1 inherited", "assistant reply 1 inherited"}
			if failed {
				want = append(want, "error error 1 inherited")
			}
			want = append(want, "user message 3 own", "assistant reply 3 own")
			if !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
			if got := read(t, store, original); got[len(got)-1] != "user waiting own" {
				t.Errorf("the original has %q", got)
			}
		})
	}
}

func read(t *testing.T, store *core.EventStore, id events.SessionID) []string {
	t.Helper()
	messages, err := Read(t.Context(), store, id)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, m := range messages {
		whose := "own"
		if m.InheritedFrom != (events.SessionID{}) {
			whose = "inherited"
			if m.InheritedFrom != original {
				t.Errorf("%q is inherited from %s", m.Text, m.InheritedFrom)
			}
		}
		lines = append(lines, m.Role+" "+m.Text+" "+whose)
	}
	return lines
}
