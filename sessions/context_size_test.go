package sessions

import (
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
)

var (
	theFork  = storetest.Must(events.ParseRuntimeSessionID("fork"))
	original = storetest.Must(events.ParseRuntimeSessionID("original"))
)

func reported(window int64) events.ContextWindowReported {
	return events.ContextWindowReported{ContextWindow: storetest.Must(events.NewTokenLimit(window))}
}

func ended(tokens int64) events.TurnEnded {
	return events.TurnEnded{ContextTokens: storetest.Must(events.NewCount(tokens))}
}

func bound(id events.RuntimeSessionID, start events.SessionStart) events.RuntimeSessionBound {
	return events.RuntimeSessionBound{RuntimeSessionID: id, Start: start, CopyOf: events.NoCopy()}
}

func copied(start events.SessionStart, of events.RuntimeSessionID) events.RuntimeSessionBound {
	return events.RuntimeSessionBound{RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("copy")), Start: start, CopyOf: events.CopiedFrom(of)}
}

func forked() events.SessionCompacted {
	return events.SessionCompacted{Fork: events.CompactedInFork(events.Fork{RuntimeSessionID: theFork})}
}

func inTurn() events.SessionCompacted {
	return events.SessionCompacted{Fork: events.NoCompactionFork()}
}

func assertContext(t *testing.T, c ContextSize, want string) {
	t.Helper()
	got, err := core.Encode(struct {
		Context ContextSize `json:"context"`
	}{c})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"context":`+want+`}` {
		t.Errorf("got %s, want context %s", got, want)
	}
}

func TestTheShareLeftIsAPercentageOfTheWindow(t *testing.T) {
	c := ContextSize{}.WindowReported(reported(1_000_000)).TurnEnded(ended(107_000))
	assertContext(t, c, `{"used":107000,"window":1000000,"left":89,"added":"none"}`)
	assertContext(t, c.TurnEnded(ended(1_200_000)), `{"used":1200000,"window":1000000,"left":0,"added":1093000}`)
}

func TestATurnThatBoundTheForkCountsThoughItStartedBeforeTheForkWasDone(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Compacted(forked()).Bound(bound(theFork, events.StartedCompaction))
	assertContext(t, c.TurnEnded(ended(800)), `{"used":800,"window":"none","left":"none","added":"none"}`)
}

func TestATurnBindingAnOlderForkDoesNotCount(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Compacted(forked()).Bound(bound(original, events.StartedCompaction))
	assertContext(t, c.TurnEnded(ended(5200)), `{"used":"compacted","window":"none","left":"none","added":"none"}`)
}

func TestATurnOnACopyGrowsFromTheOriginalsSize(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Bound(copied(events.StartedCopy, original))
	assertContext(t, c.TurnEnded(ended(5200)), `{"used":5200,"window":"none","left":"none","added":200}`)
}

func TestATurnOnACopyOfTheForkCountsAndOneBesideItDoesNot(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Compacted(forked())
	assertContext(t, c.Bound(copied(events.StartedCompaction, theFork)).TurnEnded(ended(800)), `{"used":800,"window":"none","left":"none","added":"none"}`)
	assertContext(t, c.Bound(copied(events.StartedCopy, original)).TurnEnded(ended(5200)), `{"used":"compacted","window":"none","left":"none","added":"none"}`)
}

// The fork is lost, and the next turn carries on in the runtime session this one started.
func TestATurnThatStartedANewRuntimeSessionCounts(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Compacted(forked()).Bound(bound(original, events.StartedNew))
	assertContext(t, c.TurnEnded(ended(900)), `{"used":900,"window":"none","left":"none","added":"none"}`)
}

func TestNothingWasAddedToARebuiltContext(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Bound(bound(original, events.StartedCheckpoint))
	assertContext(t, c, `{"used":5000,"window":"none","left":"none","added":"none"}`)
	assertContext(t, c.TurnEnded(ended(3000)), `{"used":3000,"window":"none","left":"none","added":"none"}`)
}

func TestAReplacedContextsSizeIsUnknownUntilATurnThatStartedAfterwardsEnds(t *testing.T) {
	const unknown = `{"used":"replaced","window":"none","left":"none","added":"none"}`
	started := events.TurnStarted{}
	c := ContextSize{}.TurnStarted(started).TurnEnded(ended(5000))
	assertContext(t, c.Replaced(events.ContextReplaced{}), unknown)
	c = c.TurnStarted(started).Replaced(events.ContextReplaced{}).TurnEnded(ended(5200))
	assertContext(t, c, unknown)
	c = c.TurnStarted(started).Bound(bound(original, events.StartedCheckpoint)).TurnEnded(ended(900))
	assertContext(t, c, `{"used":900,"window":"none","left":"none","added":"none"}`)
	assertContext(t, ContextSize{}.Compacted(forked()).Replaced(events.ContextReplaced{}).TurnStarted(started).TurnEnded(ended(900)), `{"used":900,"window":"none","left":"none","added":"none"}`)
}

func TestACompactionInATurnIsFollowedByThatTurnsOwnSize(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(155_000)).Compacted(inTurn()).TurnEnded(ended(20_000))
	assertContext(t, c, `{"used":20000,"window":"none","left":"none","added":"none"}`)
	assertContext(t, c.TurnEnded(ended(19_000)), `{"used":19000,"window":"none","left":"none","added":-1000}`)
}
