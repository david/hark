package end_turn

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest"
	"hark/harktest/storetest"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	turnID    = "00000000-0000-7000-8000-000000000002"
)

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	theTurn = storetest.Must(events.ParseTurnID(turnID))
)

func TestEndingATurnRecordsItsOutcomeAndDurationSinceItStarted(t *testing.T) {
	store := storetest.NewStore(t)
	givenStarted(t, store)

	if err := end(t, store, events.TurnFailed, "boom"); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	want := `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","reason":"error","errors":["boom"],"stopReason":"none","usage":{"inputTokens":1,"outputTokens":2,"cacheReadTokens":3,"cacheCreationTokens":4},"contextTokens":8,"runtimeCostUsd":0.5,"costUsd":0.5,"durationMs":1500,"runtimeApiDurationMs":7,"apiDurationMs":7,"prompt":"received"}`
	if got := saved[len(saved)-1]; got.Type != "turn-ended.v1" || string(got.Data) != want {
		t.Errorf("got %s %s, want %s", got.Type, got.Data, want)
	}
}

func TestATurnEndsExactlyOnce(t *testing.T) {
	store := storetest.NewStore(t)
	givenStarted(t, store)
	if err := end(t, store, events.TurnInterrupted); err != nil {
		t.Fatal(err)
	}

	if err := end(t, store, events.TurnFailed, "late"); err != nil {
		t.Fatal(err)
	}

	storetest.AssertSavedTypes(t, store, "session-created.v1", "turn-started.v1", "turn-ended.v1")
}

func TestEndingATurnThatNeverStartedIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	if err := end(t, store, events.TurnCompleted); !errors.Is(err, ErrTurnNotStarted) {
		t.Errorf("got %v, want ErrTurnNotStarted", err)
	}
}

func givenStarted(t *testing.T, store *core.EventStore) {
	t.Helper()
	storetest.Given(t, store, storetest.SessionCreated(sessionID), turnStarted())
}

func turnStarted() events.TurnStarted {
	message := storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-000000000003"))
	return events.TurnStarted{SessionID: session, TurnID: theTurn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))}
}

func end(t *testing.T, store *core.EventStore, reason events.TurnEndReason, errs ...string) error {
	t.Helper()
	command, err := Parse(session, theTurn, Outcome{
		Reason:               reason,
		Errors:               errs,
		StopReason:           "none",
		Usage:                storetest.Must(events.NewUsage(1, 2, 3, 4)),
		ContextTokens:        8,
		RuntimeCostUSD:       ptr(0.5),
		RuntimeAPIDurationMs: ptr[int64](7),
		Received:             true,
	}, harktest.Start.Add(1500*1e6))
	if err != nil {
		t.Fatal(err)
	}
	return Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command)
}

func ptr[T any](v T) *T { return &v }

func TestATurnsCostIsTheGrowthOfTheRuntimesRunningTotal(t *testing.T) {
	for _, c := range []struct {
		name       string
		earlier    []*float64
		total      *float64
		want       float64
		earlierAPI *int64
		totalAPI   *int64
		wantAPI    int64
	}{
		{"the first turn", nil, ptr(0.02), 0.02, nil, ptr[int64](100), 100},
		{"a later turn", []*float64{ptr(0.02)}, ptr(0.05), 0.03, ptr[int64](100), ptr[int64](250), 150},
		{"after a turn with no total", []*float64{ptr(0.02), nil}, ptr(0.05), 0.03, nil, ptr[int64](250), 250},
		{"a turn with no total", []*float64{ptr(0.02)}, nil, 0, ptr[int64](100), nil, 0},
		{"a total that went down", []*float64{ptr(0.05)}, ptr(0.01), 0.01, ptr[int64](900), ptr[int64](100), 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			var earlier []events.TurnEnded
			for i, cost := range c.earlier {
				e := storetest.TurnEnded(session, storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-9000-%012d", i))))
				if cost != nil {
					e.RuntimeCostUSD = storetest.Must(events.NewRuntimeCost(*cost))
				}
				if c.earlierAPI != nil && i == len(c.earlier)-1 {
					e.RuntimeAPIDurationMs = storetest.Must(events.NewRuntimeDuration(*c.earlierAPI))
				}
				earlier = append(earlier, e)
			}
			command := storetest.Must(Parse(session, theTurn, Outcome{
				Reason:               events.TurnCompleted,
				StopReason:           "end_turn",
				Usage:                events.NoUsage(),
				RuntimeCostUSD:       c.total,
				RuntimeAPIDurationMs: c.totalAPI,
			}, harktest.Start))
			var base totals
			for _, e := range earlier {
				if cost, ok := e.RuntimeCostUSD.Value(); ok {
					base.cost = cost
				}
				if api, ok := e.RuntimeAPIDurationMs.Value(); ok {
					base.api = api
				}
			}
			got, err := Decide(core.SystemActor(), command, turn{started: true, startedAt: "2026-01-01T00:00:00Z"}, base)
			if err != nil {
				t.Fatal(err)
			}
			ended := got[0].(events.TurnEnded)
			if ended.CostUSD.Float() != c.want || ended.APIDurationMs.Int() != c.wantAPI {
				t.Errorf("got cost %v and API time %d, want %v and %d", ended.CostUSD.Float(), ended.APIDurationMs.Int(), c.want, c.wantAPI)
			}
		})
	}
}

func TestTheCostBaseStartsAgainAtABinding(t *testing.T) {
	store := storetest.NewStore(t)
	earlier := storetest.TurnEnded(session, storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000001")))
	earlier.RuntimeCostUSD = storetest.Must(events.NewRuntimeCost(0.05))
	givenStarted(t, store)
	storetest.Given(t, store, earlier, events.RuntimeSessionBound{
		SessionID:        session,
		TurnID:           theTurn,
		RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("claude-2")),
		Start:            events.StartedCheckpoint,
		CopyOf:           events.NoCopy(),
	})
	command := storetest.Must(Parse(session, theTurn, Outcome{Reason: events.TurnCompleted, StopReason: "none", Usage: events.NoUsage(), RuntimeCostUSD: ptr(0.07)}, harktest.Start))

	if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	if got := string(saved[len(saved)-1].Data); !strings.Contains(got, `"runtimeCostUsd":0.07,"costUsd":0.07,`) {
		t.Errorf("got %s", got)
	}
}

func TestTheCostBaseIsReadFromTheSessionsEarlierTurns(t *testing.T) {
	store := storetest.NewStore(t)
	earlier := storetest.TurnEnded(session, storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000001")))
	earlier.RuntimeCostUSD = storetest.Must(events.NewRuntimeCost(0.02))
	givenStarted(t, store)
	storetest.Given(t, store, earlier)
	command := storetest.Must(Parse(session, theTurn, Outcome{Reason: events.TurnCompleted, StopReason: "none", Usage: events.NoUsage(), RuntimeCostUSD: ptr(0.05)}, harktest.Start))

	if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command); err != nil {
		t.Fatal(err)
	}

	saved := storetest.Saved(t, store)
	if got := string(saved[len(saved)-1].Data); !strings.Contains(got, `"runtimeCostUsd":0.05,"costUsd":0.03,`) {
		t.Errorf("got %s", got)
	}
}

func TestACompactedForksFirstTurnCountsFromItsCompactionAndNoMoreAPITimeThanItTook(t *testing.T) {
	for name, later := range map[string][]core.Event{
		"the only fork": nil,
		"a newer fork was done while the turn started": {compactedFork("fork-2", 0.75)},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			earlier := storetest.TurnEnded(session, storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000001")))
			earlier.RuntimeCostUSD = storetest.Must(events.NewRuntimeCost(0.05))
			storetest.Given(t, store, storetest.SessionCreated(sessionID), earlier, compactedFork("fork", 0.25))
			storetest.Given(t, store, turnStarted())
			storetest.Given(t, store, append(later, events.RuntimeSessionBound{SessionID: session, TurnID: theTurn, RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("fork")), Start: events.StartedCompaction, CopyOf: events.NoCopy()})...)
			command := storetest.Must(Parse(session, theTurn, Outcome{Reason: events.TurnCompleted, StopReason: "none", Usage: events.NoUsage(), RuntimeCostUSD: ptr(0.5), TurnCostUSD: ptr(0.3), RuntimeAPIDurationMs: ptr[int64](6130)}, harktest.Start.Add(3500*1e6)))

			if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command); err != nil {
				t.Fatal(err)
			}

			saved := storetest.Saved(t, store)
			if got := string(saved[len(saved)-1].Data); !strings.Contains(got, `"costUsd":0.25,`) || !strings.Contains(got, `"apiDurationMs":2500,`) {
				t.Errorf("got %s", got)
			}
		})
	}
}

func TestACopysFirstTurnCostsWhatItUsedAndLaterOnesTheTotalsGrowth(t *testing.T) {
	type ended struct {
		total, used *float64
		want        float64
	}
	for name, turns := range map[string][]ended{
		"the total starts from the original's":            {{ptr(5.02), ptr(0.02), 0.02}, {ptr(5.05), ptr(0.03), 0.03}},
		"the total starts from zero":                      {{ptr(0.02), ptr(0.02), 0.02}, {ptr(0.05), ptr(0.03), 0.03}},
		"a restart whose total starts from zero":          {{ptr(5.02), ptr(0.02), 0.02}, {ptr(0.03), ptr(0.03), 0.03}},
		"no figure for the turn":                          {{ptr(5.02), nil, 0}, {ptr(5.05), ptr(0.03), 0.03}},
		"no figure for either turn":                       {{ptr(5.02), nil, 0}, {ptr(5.05), nil, 0.03}},
		"a first turn without a result":                   {{nil, nil, 0}, {ptr(5.05), ptr(0.03), 0.03}, {ptr(5.09), nil, 0.04}},
		"a first turn without a result, then no figure":   {{nil, nil, 0}, {ptr(5.05), nil, 0}, {ptr(5.09), ptr(0.04), 0.04}},
		"a failed first turn with a total of zero":        {{ptr(0.0), ptr(0.0), 0}, {ptr(5.03), ptr(0.03), 0.03}},
		"a later figure that differs from the growth":     {{ptr(5.02), ptr(0.02), 0.02}, {ptr(5.05), ptr(0.7), 0.03}},
		"a first turn's sum with a floating point's tail": {{ptr(5.3), ptr(0.1 + 0.2), 0.3}},
	} {
		for _, start := range []events.SessionStart{events.StartedCopy, events.StartedCompaction, events.StartedReplacement} {
			t.Run(name+", "+start.String(), func(t *testing.T) {
				store := storetest.NewStore(t)
				storetest.Given(t, store, storetest.SessionCreated(sessionID), compactedFork("fork", 0.25))
				for i, c := range turns {
					turn := storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-9000-%012d", i)))
					started := turnStarted()
					started.TurnID = turn
					storetest.Given(t, store, started)
					if i == 0 {
						bound := events.RuntimeSessionBound{
							SessionID:        session,
							TurnID:           turn,
							RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("copy")),
							Start:            start,
							CopyOf:           events.CopiedFrom(storetest.Must(events.ParseRuntimeSessionID("fork"))),
						}
						if start == events.StartedReplacement {
							bound.CopyOf = events.NoCopy()
						}
						storetest.Given(t, store, bound)
					}
					command := storetest.Must(Parse(session, turn, Outcome{Reason: events.TurnCompleted, StopReason: "none", Usage: events.NoUsage(), RuntimeCostUSD: c.total, TurnCostUSD: c.used, RuntimeAPIDurationMs: ptr[int64](900_000)}, harktest.Start.Add(3600*1e9)))
					if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command); err != nil {
						t.Fatal(err)
					}
					saved := storetest.Saved(t, store)
					got := storetest.Must(core.Decode[events.TurnEnded](saved[len(saved)-1].Data))
					if got.CostUSD.Float() != c.want {
						t.Errorf("turn %d cost %v, want %v", i+1, got.CostUSD.Float(), c.want)
					}
				}
			})
		}
	}
}

func compactedFork(id string, runtimeCost float64) events.SessionCompacted {
	return events.SessionCompacted{SessionID: session, TurnID: events.NoCompactionTurn(), Trigger: events.CompactedManual, PreTokens: storetest.Must(events.NewCount(9)), Fork: events.CompactedInFork(events.Fork{
		RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID(id)),
		Usage:            events.NoUsage(),
		CostUSD:          storetest.Must(events.NewCostUSD(0.2)),
		RuntimeCostUSD:   storetest.Must(events.NewRuntimeCost(runtimeCost)),
	})}
}
