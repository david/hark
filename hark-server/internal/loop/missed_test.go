package loop

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/messages/send_message"
	"github.com/david/hark/hark-server/internal/turns/start_turn"
)

func lostTurn(number int, texts ...string) start_turn.Turn {
	turn := start_turn.Turn{Number: number, Reason: events.TurnFailed}
	for i, text := range texts {
		turn.Messages = append(turn.Messages, events.MessageReceived{
			SessionID: session,
			MessageID: storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%06d%06d", number, i))),
			From:      storetest.Must(events.ParseSender("user")),
			Text:      storetest.Must(events.ParseMessageText(text)),
			Images:    events.NoImages(),
		})
	}
	return turn
}

func missing(store *core.EventStore) (*Manager, *worker) {
	return &Manager{cfg: Config{Store: store, Log: slog.New(slog.DiscardHandler)}}, &worker{sessionID: session, ctx: context.Background()}
}

func TestLostTurnsAreToldInFullUntilTheyWouldFillTheContext(t *testing.T) {
	long := func(letter string, size int) string { return strings.Repeat(letter, size) }
	cut := func(number int) string {
		return fmt.Sprintf("\n[cut off here; read all of it with: hark message read --session \"$HARK_SESSION_ID\" | jq -r '.[] | select(.messageId == \"00000000-0000-7000-9000-%06d000000\") | .text']", number)
	}
	m, w := missing(nil)

	whole := m.missedTurns(w, []start_turn.Turn{lostTurn(3, long("a", 190<<10)), lostTurn(4, long("b", 190<<10), "more")}, nil)
	if len(whole) != 2 || whole[0].Number != 3 || whole[0].Messages[0].Text != long("a", 190<<10) || whole[1].Messages[0].Text != long("b", 190<<10) || whole[1].Messages[1].Text != "more" {
		t.Error("turns that fit were changed")
	}

	shortened := m.missedTurns(w, []start_turn.Turn{lostTurn(3, long("a", 300<<10)), lostTurn(4, long("b", 300<<10))}, nil)
	if len(shortened) != 2 || shortened[0].Messages[0].Text != long("a", 4096)+cut(3) || shortened[1].Messages[0].Text != long("b", 300<<10) {
		t.Errorf("got %d turns, the first ends with %q", len(shortened), shortened[0].Messages[0].Text[max(0, len(shortened[0].Messages[0].Text)-200):])
	}

	var many []start_turn.Turn
	for i := range 200 {
		many = append(many, lostTurn(i+1, long("a", 5000)))
	}
	left := m.missedTurns(w, many, nil)
	size := 0
	for _, turn := range left {
		size += len(turn.Note)
		for _, message := range turn.Messages {
			size += len(message.Text)
		}
	}
	dropped := 201 - len(left)
	if size > checkpointLimit+16<<10 || dropped < 1 || left[0].Number != dropped || left[len(left)-1].Number != 200 ||
		left[0].Note != fmt.Sprintf(`The %d oldest of these turns are left out, as they were too long. Read them with: hark message read --session "$HARK_SESSION_ID"`, dropped) {
		t.Errorf("got %d turns of %d bytes, the first %+v", len(left), size, left[0])
	}
}

func TestLostImagesComeNewestFirstWhileThereIsRoomAndTheOthersAreNamed(t *testing.T) {
	store := core.NewEventStore(harktest.DB(t), harktest.Clock())
	turn := func(number int, sizes ...int) start_turn.Turn {
		lost := lostTurn(number, "look")
		var refs []events.Image
		for i, size := range sizes {
			data := bytes.Repeat([]byte{byte(number*10 + i)}, size)
			refs = append(refs, events.Image{Number: storetest.Must(events.NewImageNumber(number*10 + i)), ID: events.ImageIDOf(data), MediaType: storetest.Must(events.ParseImageMediaType("image/png")), Size: storetest.Must(events.NewImageSize(int64(size))), Dimensions: events.UnknownImageDimensions()})
			if number != 4 {
				_, err := store.Append(t.Context(), nil, core.Condition{}, core.Image{ID: events.ImageIDOf(data).String(), MediaType: "image/png", Data: data})
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		lost.Messages[0].Images = storetest.Must(events.NewImageList(refs))
		return lost
	}
	const mb = 1 << 20
	m, w := missing(store)

	got := m.missedTurns(w, []start_turn.Turn{turn(1, 2*mb), turn(2, mb, mb), turn(3, mb), turn(4, 10)},
		[]protocol.InputMessage{{Images: []protocol.InputImage{{Data: make([]byte, send_message.MaxMessageImageBytes-3*mb)}}}})

	var shown []int
	for _, turn := range got {
		for _, image := range turn.Messages[0].Images {
			shown = append(shown, image.Number)
		}
	}
	if fmt.Sprint(shown) != "[20 21 30]" {
		t.Errorf("shown: %v, want [20 21 30]", shown)
	}
	for i, named := range []bool{true, false, false, true} {
		if text := got[i].Messages[0].Text; strings.Contains(text, fmt.Sprintf("look\n[not shown here: [image %d]; save it with: curl ", (i+1)*10)) != named {
			t.Errorf("turn %d says %q", i+1, text)
		}
	}
}

func TestASchedulesMessageIsARequestAndNotNews(t *testing.T) {
	for from, want := range map[string]bool{"user": false, "schedule:job:check-passed": false, "system": true, "session:" + sessionID: true} {
		if got := tellsNews(storetest.Must(events.ParseSender(from))); got != want {
			t.Errorf("tellsNews(%q) = %v", from, got)
		}
	}
}

func TestAShortenedHistoryKeepsTheNoteOfALostTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	for i := range 3 {
		happened := checkpointed(t, i+1, strings.Repeat("a", 200<<10), 0)
		if i == 2 {
			ended := happened[len(happened)-1].(events.TurnEnded)
			ended.Reason, ended.Prompt = events.TurnInterrupted, events.PromptUnconfirmed
			happened = append(happened[:2:2], ended)
		}
		storetest.Given(t, store, happened...)
	}

	got, err := Checkpoint(t.Context(), store, session, storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000999")))

	if err != nil || !strings.Contains(got, "\n["+lostNote(events.TurnInterrupted, false)+"]\n[message from user] aaa") || strings.Count(got, "This turn") != 1 {
		t.Errorf("got %d bytes, %v", len(got), err)
	}
}
