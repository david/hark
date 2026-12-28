package events

import "testing"

func TestContextWindowReportedRoundTripsAndIsTaggedWithItsSessionAndTurn(t *testing.T) {
	reported := `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","model":"claude-opus-4-7","contextWindow":1000000}`
	assertRoundTrip[ContextWindowReported](t, reported)
	assertTags[ContextWindowReported](t, reported, "session:"+sessionID, "turn:"+turnID)
	assertLoadingRefused[ContextWindowReported](t, reported, `"contextWindow":1000000`, `"contextWindow":0`, `"contextWindow":1000000`, `"contextWindow":-5`, `"model":"claude-opus-4-7"`, `"model":""`)
	assertEncodingRefused[ContextWindowReported](t, reported, func(e *ContextWindowReported) { e.ContextWindow = TokenLimit{} }, func(e *ContextWindowReported) { e.Model = ModelName{} })
}
