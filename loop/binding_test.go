package loop

import (
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
)

func TestAForksNewRuntimeSessionIsItsOwnOnlyOnceItsNoteWasReceived(t *testing.T) {
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011"))
	bound := events.RuntimeSessionBound{SessionID: session, TurnID: turn, RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("new")), Start: events.StartedNew, CopyOf: events.NoCopy()}
	original := storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-000000000009"))
	for prompt, current := range map[events.PromptReceipt]bool{events.PromptReceived: true, events.PromptUnconfirmed: false} {
		store := storetest.NewStore(t)
		ended := storetest.TurnEnded(session, turn)
		ended.Prompt = prompt
		storetest.Given(t, store, storetest.SessionForked(sessionID, original, 1), bound, ended)
		var got binding
		if err := core.Load(t.Context(), store, bindingFact(&got)); err != nil {
			t.Fatal(err)
		}
		if (got.current != nil) != current {
			t.Errorf("%s: it runs on %+v, want that %v", prompt, got.current, current)
		}
	}
}

func TestWhatATurnRunsOnIsWhatTheRuntimeSurelyReceivedATurnOn(t *testing.T) {
	position := func(n int64) events.LogPosition { return storetest.Must(events.NewLogPosition(n)) }
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011"))
	done := func(id string) core.Event {
		return events.SessionCompacted{SessionID: session, TurnID: events.NoCompactionTurn(), Trigger: events.CompactedManual, PreTokens: storetest.Must(events.NewCount(1)), Fork: events.CompactedInFork(events.Fork{
			RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID(id)),
			Usage:            events.NoUsage(),
			CostUSD:          storetest.Must(events.NewCostUSD(0)),
			RuntimeCostUSD:   events.NoRuntimeCost(),
		})}
	}
	started := func(coversTo int64) core.Event {
		return events.CompactionStarted{SessionID: session, CoversTo: position(coversTo)}
	}
	bound := func(id string, start events.SessionStart) core.Event {
		return events.RuntimeSessionBound{SessionID: session, TurnID: turn, RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID(id)), Start: start, CopyOf: events.NoCopy()}
	}
	copied := func(id string, start events.SessionStart, of string) core.Event {
		e := bound(id, start).(events.RuntimeSessionBound)
		e.CopyOf = events.CopiedFrom(storetest.Must(events.ParseRuntimeSessionID(of)))
		return e
	}
	ended := func(prompt events.PromptReceipt) core.Event {
		e := storetest.TurnEnded(session, turn)
		e.Prompt = prompt
		return e
	}
	begun := events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))}))}
	replaced := func(upTo int64) core.Event { return storetest.ContextReplaced(session, upTo, "SUMMARY") }
	const none, text = "", "the replacement"
	one, onOne, afresh := []core.Event{started(5), done("one")}, bound("one", events.StartedCompaction), bound("new", events.StartedCheckpoint)
	received, unconfirmed := ended(events.PromptReceived), ended(events.PromptUnconfirmed)
	for name, tc := range map[string]struct {
		then     []core.Event
		current  string
		waiting  string
		coversTo int64
	}{
		"waits":                           {nil, "old", "one", 5},
		"bound, not yet received":         {[]core.Event{onOne}, "old", "one", 5},
		"received":                        {[]core.Event{onOne, received}, "one", none, 0},
		"received long ago":               {[]core.Event{onOne, ended(events.PromptUnknown)}, "one", none, 0},
		"unconfirmed":                     {[]core.Event{onOne, unconfirmed}, "old", "one", 5},
		"never reached":                   {[]core.Event{unconfirmed}, "old", "one", 5},
		"unconfirmed, then received":      {[]core.Event{onOne, unconfirmed, onOne, received}, "one", none, 0},
		"unconfirmed, then never reached": {[]core.Event{onOne, unconfirmed, unconfirmed}, "old", "one", 5},
		"unconfirmed, then received without binding again, as before": {[]core.Event{onOne, unconfirmed, received}, "one", none, 0},
		"received beside it": {[]core.Event{received}, "old", "one", 5},

		"a newer one started":                            {[]core.Event{started(7)}, "old", "one", 5},
		"a newer one done":                               {[]core.Event{started(7), done("two")}, "old", "two", 7},
		"a newer one done before the older one is bound": {[]core.Event{started(7), done("two"), onOne, received}, "one", "two", 7},
		"a newer one done during its turn, received":     {[]core.Event{started(7), onOne, done("two"), received}, "one", "two", 7},
		"a newer one done during its turn, unconfirmed":  {[]core.Event{started(7), onOne, done("two"), unconfirmed}, "old", "two", 7},
		"a newer one done after it, unconfirmed":         {[]core.Event{onOne, unconfirmed, started(7), done("two")}, "old", "two", 7},
		"a newer one received after it was unconfirmed":  {[]core.Event{onOne, unconfirmed, started(7), done("two"), bound("two", events.StartedCompaction), received}, "two", none, 0},
		"a newer one unconfirmed after it, too":          {[]core.Event{onOne, unconfirmed, started(7), done("two"), bound("two", events.StartedCompaction), unconfirmed}, "old", "two", 7},

		"a copy of it bound":                             {[]core.Event{copied("copy", events.StartedCompaction, "one")}, "old", "one", 5},
		"a copy of it received":                          {[]core.Event{copied("copy", events.StartedCompaction, "one"), received}, "copy", none, 0},
		"a copy of it unconfirmed":                       {[]core.Event{copied("copy", events.StartedCompaction, "one"), unconfirmed}, "old", "one", 5},
		"a copy of it received, a newer one done":        {[]core.Event{started(7), copied("copy", events.StartedCompaction, "one"), done("two"), received}, "copy", "two", 7},
		"a copy of the old one received, it done before": {[]core.Event{copied("copy", events.StartedCopy, "old"), received}, "copy", "one", 5},
		"a copy of the old one unconfirmed":              {[]core.Event{copied("copy", events.StartedCopy, "old"), unconfirmed}, "old", "one", 5},

		"replaced, over a compaction":                   {[]core.Event{replaced(9)}, "old", text, 9},
		"replaced again":                                {[]core.Event{replaced(9), replaced(9)}, "old", text, 9},
		"replaced, the text received":                   {[]core.Event{replaced(9), begun, afresh, received}, "new", none, 0},
		"replaced, the text unconfirmed":                {[]core.Event{replaced(9), begun, afresh, unconfirmed}, "old", text, 9},
		"replaced, never reached":                       {[]core.Event{replaced(9), begun, unconfirmed}, "old", text, 9},
		"replaced during a turn":                        {[]core.Event{begun, replaced(9)}, "old", "one", 5},
		"replaced during a turn that starts from text":  {[]core.Event{begun, replaced(9), afresh, received}, "new", text, 9},
		"replaced during a turn on the compacted copy":  {[]core.Event{begun, onOne, replaced(9), received}, "one", text, 9},
		"replaced during a turn that was never reached": {[]core.Event{begun, replaced(9), unconfirmed}, "old", text, 9},
		"replaced during the first turn on a text":      {[]core.Event{replaced(9), begun, afresh, replaced(11), received}, "new", text, 11},
		"compacted after a turn on the text":            {[]core.Event{replaced(9), begun, afresh, received, started(12), done("two")}, "new", "two", 12},

		"lost, the history received":             {[]core.Event{afresh, received}, "new", none, 0},
		"lost, the history unconfirmed":          {[]core.Event{afresh, unconfirmed}, "old", "one", 5},
		"lost, a newer one done during the turn": {[]core.Event{started(7), afresh, done("two"), received}, "new", "two", 7},
		"lost, and nothing to tell":              {[]core.Event{bound("new", events.StartedNew), unconfirmed}, "new", none, 0},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID), bound("old", events.StartedNew), received)
			storetest.Given(t, store, one...)
			if len(tc.then) > 0 {
				storetest.Given(t, store, tc.then...)
			}
			var got binding
			if err := core.Load(t.Context(), store, bindingFact(&got)); err != nil {
				t.Fatal(err)
			}
			current, waiting, covers := none, none, int64(0)
			if got.current != nil {
				current = got.current.id.String()
			}
			if got.waiting != nil {
				waiting, covers = got.waiting.id.String(), got.waiting.coversTo.Int()
				if got.waiting.replacement {
					waiting = text
				}
			}
			if current != tc.current || waiting != tc.waiting || covers != tc.coversTo {
				t.Errorf("on %q with %q covering to %d waiting; want %q, %q, %d", current, waiting, covers, tc.current, tc.waiting, tc.coversTo)
			}
		})
	}
}
