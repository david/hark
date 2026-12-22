package loop

import (
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
)

func TestAForkWaitsUntilATurnRunsOnItOrItIsLost(t *testing.T) {
	position := func(n int64) events.LogPosition { return storetest.Must(events.NewLogPosition(n)) }
	compacted := func(id string, coversTo int64) []core.Event {
		return []core.Event{
			events.CompactionStarted{SessionID: session, CoversTo: position(coversTo)},
			events.SessionCompacted{SessionID: session, TurnID: events.NoCompactionTurn(), Trigger: events.CompactedManual, PreTokens: storetest.Must(events.NewCount(1)), Fork: events.CompactedInFork(events.Fork{
				RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID(id)),
				Usage:            events.NoUsage(),
				CostUSD:          storetest.Must(events.NewCostUSD(0)),
				RuntimeCostUSD:   events.NoRuntimeCost(),
			})},
		}
	}
	bound := func(id string, start events.SessionStart) core.Event {
		return events.RuntimeSessionBound{SessionID: session, TurnID: storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000011")), RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID(id)), Start: start}
	}
	two := append(compacted("one", 5), compacted("two", 7)...)
	for name, tc := range map[string]struct {
		given    []core.Event
		bound    string
		fork     string
		coversTo int64
	}{
		"done":                                {compacted("one", 5), "old", "one", 5},
		"run on":                              {append(compacted("one", 5), bound("one", events.StartedCompaction)), "one", "", 0},
		"a newer one started":                 {append(compacted("one", 5), events.CompactionStarted{SessionID: session, CoversTo: position(7)}), "old", "one", 5},
		"a newer one done":                    {two, "old", "two", 7},
		"a newer one done, the older one run": {append(two[:4:4], bound("one", events.StartedCompaction)), "one", "two", 7},
		"lost":                                {append(two[:4:4], bound("new", events.StartedCheckpoint)), "new", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, append([]core.Event{storetest.SessionCreated(sessionID), bound("old", events.StartedNew)}, tc.given...)...)
			var got binding
			if err := core.Load(t.Context(), store, bindingFact(session, &got)); err != nil {
				t.Fatal(err)
			}
			var fork string
			var covers int64
			if got.fork != nil {
				fork, covers = got.fork.id.String(), got.fork.coversTo.Int()
			}
			if got.bound != tc.bound || fork != tc.fork || covers != tc.coversTo {
				t.Errorf("bound to %q with the fork %q covering to %d waiting; want %q, %q, %d", got.bound, fork, covers, tc.bound, tc.fork, tc.coversTo)
			}
		})
	}
}
