package events

import "testing"

const runtimeSessionID = "6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f"

func TestSessionCompactedInATurnRoundTripsAndIsTaggedWithItsSessionAndTurn(t *testing.T) {
	compacted := `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","trigger":"auto","preTokens":155000,"fork":"none"}`
	assertRoundTrip[SessionCompacted](t, compacted)
	assertTags[SessionCompacted](t, compacted, "session:"+sessionID, "turn:"+turnID)
	assertLoadingRefused[SessionCompacted](t, compacted, `"trigger":"auto"`, `"trigger":"policy"`, `"preTokens":155000`, `"preTokens":-1`, `,"fork":"none"`, ``, `"fork":"none"`, `"fork":"some"`)
	assertEncodingRefused[SessionCompacted](t, compacted,
		func(e *SessionCompacted) { e.TurnID = CompactionTurn{} },
		func(e *SessionCompacted) { e.Fork = CompactionFork{} },
		func(e *SessionCompacted) { e.Fork = CompactedInFork(Fork{}) },
	)
}

func TestSessionCompactedOnAForkRoundTripsAndHasNoTurnTag(t *testing.T) {
	compacted := `{"sessionId":"` + sessionID + `","turnId":"none","trigger":"manual","preTokens":155000,"fork":{"runtimeSessionId":"` + runtimeSessionID + `","usage":{"inputTokens":1,"outputTokens":2,"cacheReadTokens":3,"cacheCreationTokens":4},"costUsd":0.25,"runtimeCostUsd":0.5}}`
	assertRoundTrip[SessionCompacted](t, compacted)
	assertTags[SessionCompacted](t, compacted, "session:"+sessionID)
	assertLoadingRefused[SessionCompacted](t, compacted, `"costUsd":0.25,`, ``, `"costUsd":0.25`, `"costUsd":0.25,"extra":1`)
}

func TestCompactionRequestedStartedAndFailedRoundTripAndAreTaggedWithTheirSession(t *testing.T) {
	requested := `{"sessionId":"` + sessionID + `"}`
	assertRoundTrip[CompactionRequested](t, requested)
	assertTags[CompactionRequested](t, requested, "session:"+sessionID)
	started := `{"sessionId":"` + sessionID + `","coversTo":7}`
	assertRoundTrip[CompactionStarted](t, started)
	assertTags[CompactionStarted](t, started, "session:"+sessionID)
	assertLoadingRefused[CompactionStarted](t, started, `"coversTo":7`, `"coversTo":0`)
	failed := `{"sessionId":"` + sessionID + `","error":"claude exited"}`
	assertRoundTrip[CompactionFailed](t, failed)
	assertTags[CompactionFailed](t, failed, "session:"+sessionID)
	assertLoadingRefused[CompactionFailed](t, failed, `claude exited`, ` `)
}
