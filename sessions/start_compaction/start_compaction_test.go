package start_compaction

import (
	"strings"
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var (
	session   = storetest.Must(events.ParseSessionID(sessionID))
	message   = storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	turn1     = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000011"))
	turn2     = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000012"))
	requested = events.CompactionRequested{SessionID: session}
	replaced  = storetest.ContextReplaced(session, 1, "SUMMARY")
)

func TestAWaitingCompactionStartsOnceNoTurnRunsAndCoversTheTurnsTheModelAnswered(t *testing.T) {
	text := events.AssistantTextAppended{SessionID: session, TurnID: turn2, MessageID: message, Text: storetest.Must(events.ParseTextPiece("PELI"))}
	const covers = `{"sessionId":"` + sessionID + `","coversTo":`
	const fails = `{"sessionId":"` + sessionID + `","error":"`
	for name, tc := range map[string]struct {
		given []core.Event
		want  string
	}{
		"after a turn":                         {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted), requested}, covers + "3}"},
		"requested during the turn that ended": {[]core.Event{started(turn1), requested, ended(turn1, events.TurnCompleted)}, covers + "4}"},
		"interrupted after an answer":          {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted), started(turn2), requested, text, ended(turn2, events.TurnInterrupted)}, covers + "7}"},
		"interrupted before any answer":        {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted), started(turn2), requested, ended(turn2, events.TurnInterrupted)}, covers + "3}"},
		"no turn answered":                     {[]core.Event{started(turn1), requested, ended(turn1, events.TurnInterrupted)}, fails + "session " + sessionID + " has nothing to compact: "},
		"killed during the turn":               {[]core.Event{started(turn1), requested, events.SessionKilled{SessionID: session}}, fails + killedBefore},
		"archived during the turn":             {[]core.Event{started(turn1), requested, events.SessionArchived{SessionID: session}}, fails + archivedBefore},
		"replaced during the turn":             {[]core.Event{started(turn1), requested, replaced, ended(turn1, events.TurnCompleted)}, fails + "session " + sessionID + " has nothing new to compact: its context was replaced"},
		"replaced before the turn":             {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted), replaced, started(turn2), requested, ended(turn2, events.TurnCompleted)}, covers + "7}"},
		"replaced, a turn never answered":      {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted), replaced, started(turn2), requested, ended(turn2, events.TurnInterrupted)}, fails + "session " + sessionID + " has nothing new to compact: its context was replaced"},
		"a turn still runs":                    {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted), started(turn2), requested}, ""},
		"none requested":                       {[]core.Event{started(turn1), ended(turn1, events.TurnCompleted)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, append([]core.Event{storetest.SessionCreated(sessionID)}, tc.given...)...)
			before := len(storetest.Saved(t, store))

			var began [2]bool
			for i := range began {
				var err error
				if began[i], err = Handle(t.Context(), store, core.SystemActor(), core.NoClient(), Parse(session)); err != nil {
					t.Fatal(err)
				}
			}

			if began != [2]bool{strings.HasPrefix(tc.want, covers)} {
				t.Errorf("said it started %v", began)
			}
			got := ""
			for _, e := range storetest.Saved(t, store)[before:] {
				got += string(e.Data)
			}
			if !strings.HasPrefix(got, tc.want) || (got == "") != (tc.want == "") || strings.Count(got, "sessionId") > 1 {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func started(turn events.TurnID) events.TurnStarted {
	return events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func ended(turn events.TurnID, reason events.TurnEndReason) events.TurnEnded {
	e := storetest.TurnEnded(session, turn)
	e.Reason = reason
	return e
}
