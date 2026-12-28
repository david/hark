package sessions

import (
	"encoding/json/v2"
	"slices"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var session = storetest.Must(events.ParseSessionID(sessionID))

func TestAForksNewRuntimeSessionIsItsOwnOnlyOnceItsNoteWasReceived(t *testing.T) {
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011"))
	bound := events.RuntimeSessionBound{SessionID: session, TurnID: turn, RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("new")), Start: events.StartedNew, CopyOf: events.NoCopy()}
	original := storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-000000000009"))
	for prompt, current := range map[events.PromptReceipt]bool{events.PromptReceived: true, events.PromptUnconfirmed: false} {
		store := storetest.NewStore(t)
		ended := storetest.TurnEnded(session, turn)
		ended.Prompt = prompt
		storetest.Given(t, store, storetest.SessionForked(sessionID, original, 1), bound, ended)
		var got Binding
		if err := core.Load(t.Context(), store, BindingOf(&got)); err != nil {
			t.Fatal(err)
		}
		if (got.Current != nil) != current {
			t.Errorf("%s: it runs on %+v, want that %v", prompt, got.Current, current)
		}
	}
}

func TestTheRuntimeSessionThatHoldsTheConversationIsToldWithTheEndOfItsLastReceivedTurn(t *testing.T) {
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011"))
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-9000-000000000001"))
	turnOn := func(id string, start events.SessionStart, prompt events.PromptReceipt) []core.Event {
		whole := storetest.Turn(session, turn, message)
		ended := whole[1].(events.TurnEnded)
		ended.Prompt = prompt
		return []core.Event{whole[0], events.RuntimeSessionBound{SessionID: session, TurnID: turn, RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID(id)), Start: start, CopyOf: events.NoCopy()}, ended}
	}
	answered, lost := events.PromptReceived, events.PromptUnconfirmed
	first := turnOn("one", events.StartedNew, answered)
	handed := storetest.HandedOver(session, 4, "two")
	for name, tc := range map[string]struct {
		happened []core.Event
		want     string
	}{
		"no turn yet":                      {nil, `"none"`},
		"a turn that runs":                 {first[:2], `"none"`},
		"a turn that was never received":   {turnOn("one", events.StartedNew, lost), `"none"`},
		"a turn":                           {first, `{"id":"one","upTo":4}`},
		"a later turn that runs":           {slices.Concat(first, first[:1]), `{"id":"one","upTo":4}`},
		"a later turn that was lost":       {slices.Concat(first, turnOn("copy", events.StartedCheckpoint, lost)), `{"id":"one","upTo":4}`},
		"handed over":                      {slices.Concat(first, []core.Event{handed}), `"none"`},
		"handed over during a turn":        {slices.Concat(first, first[:1], []core.Event{handed}), `"none"`},
		"handed over, and a turn answered": {slices.Concat(first, []core.Event{handed}, turnOn("two", events.StartedReplacement, answered)), `{"id":"two","upTo":8}`},
		"handed over, and a turn lost":     {slices.Concat(first, []core.Event{handed}, turnOn("two", events.StartedReplacement, lost)), `"none"`},
		"replaced with a text":             {slices.Concat(first, []core.Event{storetest.ContextReplaced(session, 4, "SUMMARY")}), `"none"`},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			if len(tc.happened) > 0 {
				storetest.Given(t, store, tc.happened...)
			}
			var b Binding
			if err := core.Load(t.Context(), store, BindingOf(&b)); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(b.RuntimeSession())
			if err != nil || string(got) != tc.want {
				t.Errorf("got %s, %v, want %s", got, err, tc.want)
			}
		})
	}
}

func TestWhatATurnRunsOnIsWhatTheRuntimeSurelyReceivedATurnOn(t *testing.T) {
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011"))
	handed := func(id string, upTo int64) core.Event { return storetest.HandedOver(session, upTo, id) }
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
	onOne, afresh := bound("one", events.StartedReplacement), bound("new", events.StartedCheckpoint)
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

		"a newer one": {[]core.Event{handed("two", 7)}, "old", "two", 7},
		"a newer one before the older one is bound":     {[]core.Event{begun, handed("two", 7), onOne, received}, "one", "two", 7},
		"a newer one during its turn, received":         {[]core.Event{begun, onOne, handed("two", 7), received}, "one", "two", 7},
		"a newer one during its turn, unconfirmed":      {[]core.Event{begun, onOne, handed("two", 7), unconfirmed}, "old", "two", 7},
		"a newer one after it, unconfirmed":             {[]core.Event{begun, onOne, unconfirmed, handed("two", 7)}, "old", "two", 7},
		"a newer one received after it was unconfirmed": {[]core.Event{begun, onOne, unconfirmed, handed("two", 7), begun, bound("two", events.StartedReplacement), received}, "two", none, 0},
		"a newer one unconfirmed after it, too":         {[]core.Event{begun, onOne, unconfirmed, handed("two", 7), begun, bound("two", events.StartedReplacement), unconfirmed}, "old", "two", 7},

		"a copy of it bound":                         {[]core.Event{copied("copy", events.StartedReplacement, "one")}, "old", "one", 5},
		"a copy of it received":                      {[]core.Event{copied("copy", events.StartedReplacement, "one"), received}, "copy", none, 0},
		"a copy of it unconfirmed":                   {[]core.Event{copied("copy", events.StartedReplacement, "one"), unconfirmed}, "old", "one", 5},
		"a copy of it received, a newer one done":    {[]core.Event{begun, copied("copy", events.StartedReplacement, "one"), handed("two", 7), received}, "copy", "two", 7},
		"a copy of the old one received, it waiting": {[]core.Event{copied("copy", events.StartedCopy, "old"), received}, "copy", "one", 5},
		"a copy of the old one unconfirmed":          {[]core.Event{copied("copy", events.StartedCopy, "old"), unconfirmed}, "old", "one", 5},

		"replaced, over one that waits":                 {[]core.Event{replaced(9)}, "old", text, 9},
		"replaced again":                                {[]core.Event{replaced(9), replaced(9)}, "old", text, 9},
		"replaced, the text received":                   {[]core.Event{replaced(9), begun, afresh, received}, "new", none, 0},
		"replaced, the text unconfirmed":                {[]core.Event{replaced(9), begun, afresh, unconfirmed}, "old", text, 9},
		"replaced, never reached":                       {[]core.Event{replaced(9), begun, unconfirmed}, "old", text, 9},
		"replaced during a turn":                        {[]core.Event{begun, replaced(9)}, "old", "one", 5},
		"replaced during a turn that starts from text":  {[]core.Event{begun, replaced(9), afresh, received}, "new", text, 9},
		"replaced during a turn on it":                  {[]core.Event{begun, onOne, replaced(9), received}, "one", text, 9},
		"replaced during a turn that was never reached": {[]core.Event{begun, replaced(9), unconfirmed}, "old", text, 9},
		"replaced during the first turn on a text":      {[]core.Event{replaced(9), begun, afresh, replaced(11), received}, "new", text, 11},
		"handed over after a turn on the text":          {[]core.Event{replaced(9), begun, afresh, received, handed("two", 12)}, "new", "two", 12},

		"lost, the history received":        {[]core.Event{afresh, received}, "new", none, 0},
		"lost, the history unconfirmed":     {[]core.Event{afresh, unconfirmed}, "old", "one", 5},
		"lost, a newer one during the turn": {[]core.Event{begun, afresh, handed("two", 7), received}, "new", "two", 7},
		"lost, and nothing to tell":         {[]core.Event{bound("new", events.StartedNew), unconfirmed}, "new", none, 0},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID), bound("old", events.StartedNew), received)
			storetest.Given(t, store, handed("one", 5))
			if len(tc.then) > 0 {
				storetest.Given(t, store, tc.then...)
			}
			var got Binding
			if err := core.Load(t.Context(), store, BindingOf(&got)); err != nil {
				t.Fatal(err)
			}
			current, waiting, covers := none, none, int64(0)
			if got.Current != nil {
				current = got.Current.ID.String()
			}
			if got.Waiting != nil {
				waiting, covers = got.Waiting.ID.String(), got.Waiting.CoversTo.Int()
				if got.Waiting.Start == events.StartedCheckpoint {
					waiting = text
				}
			}
			if current != tc.current || waiting != tc.waiting || covers != tc.coversTo {
				t.Errorf("on %q with %q covering to %d waiting; want %q, %q, %d", current, waiting, covers, tc.current, tc.waiting, tc.coversTo)
			}
		})
	}
}
