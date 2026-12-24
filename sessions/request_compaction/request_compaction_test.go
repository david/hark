package request_compaction

import (
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
	"hark/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	message = storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	turn1   = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000011"))
	turn2   = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-000000000012"))
	fork    = events.CompactedInFork(events.Fork{
		RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("fork")),
		Usage:            events.NoUsage(),
		CostUSD:          storetest.Must(events.NewCostUSD(0)),
		RuntimeCostUSD:   events.NoRuntimeCost(),
	})
	requested = events.CompactionRequested{SessionID: session}
	started   = events.CompactionStarted{SessionID: session, CoversTo: storetest.Must(events.NewLogPosition(3))}
	failed    = events.CompactionFailed{SessionID: session, Error: storetest.Must(events.ParseCompactionError("boom"))}
	compacted = events.SessionCompacted{SessionID: session, TurnID: events.NoCompactionTurn(), Trigger: events.CompactedManual, PreTokens: storetest.Must(events.NewCount(1)), Fork: fork}
)

func TestARequestIsRecordedOrRefusedWithNothingRecorded(t *testing.T) {
	ended := []core.Event{storetest.SessionCreated(sessionID), turnStarted(turn1), storetest.TurnEnded(session, turn1)}
	with := func(more ...core.Event) []core.Event { return append(ended[:len(ended):len(ended)], more...) }
	interrupted := storetest.TurnEnded(session, turn2)
	interrupted.Reason = events.TurnInterrupted
	for name, tc := range map[string]struct {
		given     []core.Event
		supported bool
		want      error
	}{
		"after a turn":                       {ended, true, nil},
		"during the first turn":              {ended[:2], true, nil},
		"during a turn after a compaction":   {with(requested, started, compacted, turnStarted(turn2)), true, nil},
		"after another turn":                 {with(requested, started, compacted, turnStarted(turn2), storetest.TurnEnded(session, turn2)), true, nil},
		"after a failure":                    {with(requested, started, failed), true, nil},
		"after a request that never started": {with(requested, failed), true, nil},

		"missing":              {nil, true, sessions.ErrNotFound{SessionID: session}},
		"killed":               {with(events.SessionKilled{SessionID: session}), true, sessions.ErrKilled{SessionID: session}},
		"archived":             {with(events.SessionArchived{SessionID: session}), true, sessions.ErrArchived{SessionID: session}},
		"unsupported runtime":  {ended, false, ErrUnsupported{storetest.Must(events.ParseRuntimeName("scripted"))}},
		"no turn yet":          {ended[:1], true, sessions.ErrNothingToCompact{SessionID: session}},
		"waiting":              {with(turnStarted(turn2), requested), true, ErrCompacting{session}},
		"running":              {with(requested, started), true, ErrCompacting{session}},
		"nothing new":          {with(requested, started, compacted), true, sessions.ErrNothingToCompact{SessionID: session, Compacted: true}},
		"replaced":             {with(storetest.ContextReplaced(session, 3, "SUMMARY")), true, sessions.ErrNothingToCompact{SessionID: session, Replaced: true}},
		"nothing new answered": {with(requested, started, compacted, turnStarted(turn2), interrupted), true, sessions.ErrNothingToCompact{SessionID: session, Compacted: true}},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, tc.given...)
			position, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), Parse(session, func(events.RuntimeName) bool { return tc.supported }))
			if err != tc.want {
				t.Errorf("got %v, want %v", err, tc.want)
			}
			saved := storetest.Saved(t, store)
			want := len(tc.given)
			if tc.want == nil {
				want++
				if last := saved[len(saved)-1]; last.Type != "compaction-requested.v1" || last.Position != position {
					t.Errorf("got %s at %d, returned %d", last.Type, last.Position, position)
				}
			}
			if len(saved) != want {
				t.Errorf("%d events, want %d", len(saved), want)
			}
		})
	}
}

func turnStarted(turn events.TurnID) events.TurnStarted {
	return events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}
