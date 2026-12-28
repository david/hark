package replace_context

import (
	"errors"
	"fmt"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	forkID    = "00000000-0000-7000-8000-000000000002"
)

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	fork    = storetest.Must(events.ParseSessionID(forkID))
	message = storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
)

func turnID(n int) events.TurnID {
	return storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-9000-%012d", 10+n)))
}

func command(id events.SessionID, upTo int64) Command {
	return storetest.Must(Parse(id, upTo, "SUMMARY", "", events.UnknownReplacementUsage(), events.UnknownReplacementCost()))
}

func TestAPositionBetweenTurnsIsTakenAndAnyOtherRefusedWithNothingRecorded(t *testing.T) {
	text := func(n int) core.Event {
		return events.AssistantTextAppended{SessionID: session, TurnID: turnID(n), MessageID: message, Text: storetest.Must(events.ParseTextPiece("x"))}
	}
	// The first turn is at 3 to 8, the second at 9 to 10, and a third, when it runs, starts at 11.
	happened := []core.Event{storetest.SessionCreated(sessionID), storetest.MessageReceived(session, message, "hi")}
	first := storetest.Turn(session, turnID(1), message)
	happened = append(happened, first[0], text(1), text(1), text(1), text(1), first[1])
	happened = append(happened, storetest.Turn(session, turnID(2), message)...)
	running := []core.Event{storetest.Turn(session, turnID(3), message)[0], text(3), text(3)}
	for name, tc := range map[string]struct {
		then []core.Event
		upTo int64
		want error
	}{
		"before the first turn":       {nil, 2, nil},
		"after a turn":                {nil, 8, nil},
		"after the last turn":         {nil, 10, nil},
		"before the turn that runs":   {running, 10, nil},
		"while archived":              {[]core.Event{events.SessionArchived{SessionID: session}}, 10, nil},
		"the same again":              {[]core.Event{storetest.ContextReplaced(session, 8, "A")}, 8, nil},
		"further than the last":       {[]core.Event{storetest.ContextReplaced(session, 8, "A")}, 10, nil},
		"another session's position":  {[]core.Event{storetest.SessionCreated(forkID)}, 11, nil},
		"at a turn's start":           {nil, 3, ErrInTurn{3, 2}},
		"nearer to the turn's start":  {nil, 4, ErrInTurn{4, 2}},
		"nearer to the turn's end":    {nil, 6, ErrInTurn{6, 8}},
		"in the turn that runs":       {running, 13, ErrInTurn{13, 10}},
		"past the end":                {nil, 11, ErrPastEnd{11}},
		"less far than the last":      {[]core.Event{storetest.ContextReplaced(session, 10, "A")}, 8, ErrReplacedFurther{session, 10}},
		"in a turn and less far, too": {[]core.Event{storetest.ContextReplaced(session, 10, "A")}, 6, ErrReplacedFurther{session, 10}},
		"while killed":                {[]core.Event{events.SessionKilled{SessionID: session}}, 10, sessions.ErrKilled{SessionID: session}},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, happened...)
			if len(tc.then) > 0 {
				storetest.Given(t, store, tc.then...)
			}
			before := len(storetest.Saved(t, store))
			position, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), command(session, tc.upTo))
			if err != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			added := storetest.Saved(t, store)[before:]
			if err != nil && len(added) > 0 || err == nil && (len(added) != 1 || added[0].Type != "context-replaced.v1" || added[0].Position != position) {
				t.Errorf("returned %d and recorded %+v", position, added)
			}
		})
	}
}

// lost is a turn that ended with no sign that the runtime received its messages.
func lost(session events.SessionID, n int) []core.Event {
	turn := storetest.Turn(session, turnID(n), message)
	ended := turn[1].(events.TurnEnded)
	ended.Reason, ended.Prompt = events.TurnFailed, events.PromptUnconfirmed
	return []core.Event{turn[0], ended}
}

func TestAReplacementCoversALostTurnOnlyWithALaterOneThatWasReceived(t *testing.T) {
	store := storetest.NewStore(t)
	check := func(when string, id events.SessionID, upTo int64, want error) {
		t.Helper()
		if _, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), command(id, upTo)); err != want {
			t.Errorf("%s, up to %d: got %v, want %v", when, upTo, err, want)
		}
	}
	storetest.Given(t, store, storetest.SessionCreated(sessionID), storetest.MessageReceived(session, message, "hi"))
	storetest.Given(t, store, lost(session, 1)...)
	storetest.Given(t, store, lost(session, 2)...)
	check("never received", session, 4, ErrUnreceived{4, 2})
	check("never received", session, 6, ErrUnreceived{6, 2})
	storetest.Given(t, store, storetest.SessionForked(forkID, session, 6))
	check("never received in a fork", fork, 6, ErrUnreceived{6, 2})
	storetest.Given(t, store, storetest.Turn(fork, turnID(3), message)...)
	storetest.Given(t, store, storetest.Turn(session, turnID(4), message)...)
	check("before the turn that got them again", fork, 7, ErrUnreceived{7, 9})
	check("after the turn that got them again", fork, 9, nil)
	check("after the turn that got them again", session, 11, nil)
	storetest.Given(t, store, lost(session, 5)...)
	storetest.Given(t, store, storetest.Turn(session, turnID(6), message)[0])
	check("lost since, with a turn running", session, 16, ErrUnreceived{16, 13})
	check("before the lost one", session, 13, nil)
}

func TestAForksContextIsReplacedOverWhatItInheritedToo(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), storetest.MessageReceived(session, message, "hi"))
	storetest.Given(t, store, storetest.Turn(session, turnID(1), message)...)
	storetest.Given(t, store, storetest.Turn(session, turnID(2), message)...)
	storetest.Given(t, store, storetest.ContextReplaced(session, 4, "A"))
	storetest.Given(t, store, storetest.SessionForked(forkID, session, 7), storetest.ContextReplaced(session, 7, "the original's"))
	for _, tc := range []struct {
		upTo int64
		want error
	}{{2, ErrReplacedFurther{fork, 4}}, {5, ErrInTurn{5, 4}}, {6, nil}} {
		if _, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), command(fork, tc.upTo)); err != tc.want {
			t.Errorf("up to %d: got %v, want %v", tc.upTo, err, tc.want)
		}
	}
}

func TestARuntimeSessionThatASessionUsesIsRefusedWhicheverSessionThatIs(t *testing.T) {
	store := storetest.NewStore(t)
	id := func(raw string) events.RuntimeSessionID { return storetest.Must(events.ParseRuntimeSessionID(raw)) }
	bound := events.RuntimeSessionBound{SessionID: fork, TurnID: turnID(9), RuntimeSessionID: id("bound"), Start: events.StartedNew, CopyOf: events.NoCopy()}
	storetest.Given(t, store, storetest.SessionCreated(forkID), bound, storetest.HandedOver(fork, 1, "given"), storetest.SessionCreated(sessionID))
	storetest.Given(t, store, storetest.Turn(session, turnID(1), message)...)
	for raw, want := range map[string]error{"bound": ErrRuntimeSessionUsed{id("bound"), fork}, "given": ErrRuntimeSessionUsed{id("given"), fork}, "free": nil} {
		command := storetest.Must(Parse(session, 6, "", raw, events.UnknownReplacementUsage(), events.UnknownReplacementCost()))
		if _, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), command); err != want {
			t.Errorf("%s: got %v, want %v", raw, err, want)
		}
	}
	if _, err := Parse(session, 6, "SUMMARY", "free", events.UnknownReplacementUsage(), events.UnknownReplacementCost()); err != ErrTwoReplacements {
		t.Errorf("a text and a runtime session: got %v, want %v", err, ErrTwoReplacements)
	}
}

func TestAReplacementOfASessionThatDoesNotExistIsRefused(t *testing.T) {
	if _, err := Handle(t.Context(), storetest.NewStore(t), core.UserActor(), core.NoClient(), command(session, 1)); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}
