package sessions

import (
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

var (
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

func TestATurnOnACopyGrowsFromTheOriginalsSize(t *testing.T) {
	c := ContextSize{}.TurnEnded(ended(5000)).Bound(copied(events.StartedCopy, original))
	assertContext(t, c.TurnEnded(ended(5200)), `{"used":5200,"window":"none","left":"none","added":200}`)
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
	for _, start := range []events.SessionStart{events.StartedCheckpoint, events.StartedReplacement} {
		c := c.TurnStarted(started).Bound(bound(original, start))
		assertContext(t, c.TurnEnded(ended(0)), unknown)
		assertContext(t, c.TurnEnded(ended(900)), `{"used":900,"window":"none","left":"none","added":"none"}`)
	}
}
