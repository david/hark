package end_compaction

import (
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var session = storetest.Must(events.ParseSessionID(sessionID))

func TestAStartedCompactionEndsOnce(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.CompactionStarted{SessionID: session, CoversTo: storetest.Must(events.NewLogPosition(1))})

	end(t, store, Outcome{RuntimeSessionID: "fork", Trigger: "manual", PreTokens: 9, Usage: storetest.Must(events.NewUsage(1, 2, 3, 4)), CostUSD: 0.25})
	end(t, store, Outcome{Error: "too late"})

	saved := storetest.Saved(t, store)
	want := `{"sessionId":"` + sessionID + `","turnId":"none","trigger":"manual","preTokens":9,"fork":{"runtimeSessionId":"fork","usage":{"inputTokens":1,"outputTokens":2,"cacheReadTokens":3,"cacheCreationTokens":4},"costUsd":0.25,"runtimeCostUsd":"none"}}`
	if len(saved) != 3 || string(saved[2].Data) != want {
		t.Errorf("got %d events, the last %s; want 3 and %s", len(saved), saved[len(saved)-1].Data, want)
	}
}

func TestARuntimeCompactingItselfInATurnDoesNotEndARunningCompaction(t *testing.T) {
	store := storetest.NewStore(t)
	turn := storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000002"))
	storetest.Given(t, store,
		storetest.SessionCreated(sessionID),
		events.CompactionStarted{SessionID: session, CoversTo: storetest.Must(events.NewLogPosition(1))},
		events.SessionCompacted{SessionID: session, TurnID: events.CompactedInTurn(turn), Trigger: events.CompactedAuto, PreTokens: storetest.Must(events.NewCount(1)), Fork: events.NoCompactionFork()},
	)

	end(t, store, Outcome{Error: "boom"})

	storetest.AssertSavedTypes(t, store, "session-created.v1", "compaction-started.v1", "session-compacted.v1", "compaction-failed.v1")
}

func TestACompactionOfAContextThatWasReplacedMeanwhileFails(t *testing.T) {
	store := storetest.NewStore(t)
	started := events.CompactionStarted{SessionID: session, CoversTo: storetest.Must(events.NewLogPosition(1))}
	done := Outcome{RuntimeSessionID: "fork", Trigger: "manual", Usage: events.NoUsage()}
	storetest.Given(t, store, storetest.SessionCreated(sessionID), started, storetest.ContextReplaced(session, 1, "SUMMARY"))

	end(t, store, done)
	storetest.AssertSavedTypes(t, store, "session-created.v1", "compaction-started.v1", "context-replaced.v1", "compaction-failed.v1")

	storetest.Given(t, store, started)
	end(t, store, done)
	if saved := storetest.Saved(t, store); saved[len(saved)-1].Type != "session-compacted.v1" {
		t.Errorf("a compaction that started after it ended with %s", saved[len(saved)-1].Type)
	}
}

func TestACompactionWithoutAForkIDIsRefused(t *testing.T) {
	if _, err := Parse(session, Outcome{Trigger: "manual", Usage: events.NoUsage()}); err == nil {
		t.Error("parsed, want an error")
	}
}

func end(t *testing.T, store *core.EventStore, outcome Outcome) {
	t.Helper()
	if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), storetest.Must(Parse(session, outcome))); err != nil {
		t.Fatal(err)
	}
}
