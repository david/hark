package start_turn

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var id = storetest.Must(events.ParseSessionID(sessionID))

func received(n int) events.MessageReceived {
	return events.MessageReceived{
		SessionID: id,
		MessageID: storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-8000-%012d", 100+n))),
		From:      storetest.Must(events.ParseSender("user")),
		Text:      storetest.Must(events.ParseMessageText("hi")),
		Images:    events.NoImages(),
	}
}

func turnID(n int) string {
	return fmt.Sprintf("00000000-0000-7000-8000-%012d", 200+n)
}

func TestATurnConsumesEveryPendingMessageInArrivalOrder(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), received(1), received(2))

	started, err := start(t, store, 1)
	if err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	want := `{"sessionId":"` + sessionID + `","turnId":"` + turnID(1) + `","messageIds":["00000000-0000-7000-8000-000000000101","00000000-0000-7000-8000-000000000102"]}`
	if got := string(saved[len(saved)-1].Data); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if started.Number != 1 || len(started.Messages) != 2 || !reflect.DeepEqual(started.Messages[1], received(2)) {
		t.Errorf("got %+v", started)
	}
}

func TestTheNextTurnTakesOnlyWhatArrivedSinceAndCountsTurns(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), received(1))
	if _, err := start(t, store, 1); err != nil {
		t.Fatal(err)
	}
	storetest.Given(t, store, ended(1), received(2))

	started, err := start(t, store, 2)

	if err != nil || started.Number != 2 || len(started.Messages) != 1 || !reflect.DeepEqual(started.Messages[0], received(2)) {
		t.Errorf("got %+v, %v", started, err)
	}
}

func TestAStartIsRefusedWhileATurnIsOpenOrNothingIsPending(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	if _, err := start(t, store, 1); !errors.Is(err, ErrNothingPending) {
		t.Errorf("got %v, want ErrNothingPending", err)
	}
	storetest.Given(t, store, received(1))
	if _, err := start(t, store, 1); err != nil {
		t.Fatal(err)
	}
	storetest.Given(t, store, received(2))
	if _, err := start(t, store, 2); !errors.Is(err, ErrTurnOpen) {
		t.Errorf("got %v, want ErrTurnOpen", err)
	}
}

func TestAStartForAMissingSessionIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	if _, err := start(t, store, 1); !errors.As(err, &sessions.ErrNotFound{}) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestAMessageArrivingBetweenTheReadAndTheAppendMakesTheStartConflict(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), received(1))
	command := storetest.Must(Parse(id, turnID(1)))
	var state session
	err := core.Execute(t.Context(), store, core.SystemActor(), core.NoClient(),
		func() ([]core.Event, error) {
			storetest.Given(t, store, received(2))
			return Decide(core.SystemActor(), command, state)
		},
		sessionState([]core.Tag{id.Tag()}, &state),
	)

	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}
	started, err := start(t, store, 1)
	if err != nil || len(started.Messages) != 2 {
		t.Errorf("the retry got %+v, %v; want both messages", started, err)
	}
}

func start(t *testing.T, store *core.EventStore, n int) (Started, error) {
	t.Helper()
	command := storetest.Must(Parse(id, turnID(n)))
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}

func ended(n int) events.TurnEnded {
	return storetest.TurnEnded(id, storetest.Must(events.ParseTurnID(turnID(n))))
}

func TestAKilledSessionNeverStartsATurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), received(1), events.SessionKilled{SessionID: id})
	if _, err := start(t, store, 1); !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}

func TestAnArchivedSessionStartsNoTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), received(1), events.SessionArchived{SessionID: id})
	if _, err := start(t, store, 1); !errors.As(err, &sessions.ErrArchived{}) {
		t.Errorf("got %v, want ErrArchived", err)
	}
}

func TestAStartTellsOfTheTurnsLostSinceTheLastOneReceived(t *testing.T) {
	lost := func(n int, reason events.TurnEndReason) events.TurnEnded {
		e := ended(n)
		e.Reason, e.Prompt = reason, events.PromptUnconfirmed
		return e
	}
	unknown := func(n int) events.TurnEnded {
		e := ended(n)
		e.Prompt = events.PromptUnknown
		return e
	}
	for name, tc := range map[string]struct {
		ends []events.TurnEnded
		want string
	}{
		"none":                    {[]events.TurnEnded{ended(1)}, ""},
		"every one, in order":     {[]events.TurnEnded{ended(1), lost(2, events.TurnInterrupted), lost(3, events.TurnFailed), lost(4, events.TurnFailed), lost(5, events.TurnInterrupted)}, "2 interrupted, 3 error, 4 error, 5 interrupted, "},
		"none once received":      {[]events.TurnEnded{lost(1, events.TurnFailed), ended(2)}, ""},
		"only those after it":     {[]events.TurnEnded{lost(1, events.TurnFailed), ended(2), lost(3, events.TurnFailed)}, "3 error, "},
		"never one from long ago": {[]events.TurnEnded{unknown(1)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			for i, end := range tc.ends {
				storetest.Given(t, store, received(i+1))
				if _, err := start(t, store, i+1); err != nil {
					t.Fatal(err)
				}
				storetest.Given(t, store, end)
			}
			next := len(tc.ends) + 1
			storetest.Given(t, store, received(next))

			started, err := start(t, store, next)

			got := ""
			for _, turn := range started.Lost {
				got += fmt.Sprintf("%d %s, ", turn.Number, turn.Reason)
				if !reflect.DeepEqual(turn.Messages, []events.MessageReceived{received(turn.Number)}) {
					t.Errorf("turn %d has %+v", turn.Number, turn.Messages)
				}
			}
			if err != nil || got != tc.want || len(started.Messages) != 1 {
				t.Errorf("got %q and %d messages, %v; want %q", got, len(started.Messages), err, tc.want)
			}
		})
	}
}

func TestAForksTurnsGoOnFromTheOnesItInherited(t *testing.T) {
	const forkID = "00000000-0000-7000-8000-000000000002"
	fork := storetest.Must(events.ParseSessionID(forkID))
	lose := func(session events.SessionID, n int) events.TurnEnded {
		e := storetest.TurnEnded(session, storetest.Must(events.ParseTurnID(turnID(n))))
		e.Reason, e.Prompt = events.TurnFailed, events.PromptUnconfirmed
		return e
	}
	store := storetest.NewStore(t)
	startOn := func(session events.SessionID, n int) string {
		t.Helper()
		started, err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), storetest.Must(Parse(session, turnID(n))))
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprintf("turn %d with %d", started.Number, len(started.Messages))
		for _, turn := range started.Lost {
			got += fmt.Sprintf(", lost %d with %d", turn.Number, len(turn.Messages))
		}
		return got
	}
	arrives := func(session events.SessionID, n int) {
		t.Helper()
		message := received(n)
		message.SessionID = session
		storetest.Given(t, store, message)
	}
	assert := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	arrives(id, 1)
	startOn(id, 1)
	storetest.Given(t, store, ended(1))
	arrives(id, 2)
	startOn(id, 2)
	storetest.Given(t, store, lose(id, 2))
	arrives(id, 3)
	storetest.Given(t, store, storetest.SessionForked(forkID, id, int64(len(storetest.Saved(t, store)))))

	if _, err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), storetest.Must(Parse(fork, turnID(4)))); !errors.Is(err, ErrNothingPending) {
		t.Errorf("got %v, want ErrNothingPending: the waiting message is the original's", err)
	}
	arrives(fork, 4)
	assert(startOn(fork, 4), "turn 3 with 1, lost 2 with 1")
	storetest.Given(t, store, lose(fork, 4))
	arrives(fork, 5)
	assert(startOn(fork, 5), "turn 4 with 1, lost 2 with 1, lost 3 with 1")
	storetest.Given(t, store, storetest.TurnEnded(fork, storetest.Must(events.ParseTurnID(turnID(5)))))
	arrives(fork, 6)
	assert(startOn(fork, 6), "turn 5 with 1")
	assert(startOn(id, 3), "turn 3 with 1, lost 2 with 1")
}
