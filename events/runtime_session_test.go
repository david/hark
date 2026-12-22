package events

import "testing"

func TestRuntimeSessionBoundRoundTripsAndIsTaggedWithItsSessionAndTurn(t *testing.T) {
	bound := `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","runtimeSessionId":"6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f","start":"new"}`
	assertRoundTrip[RuntimeSessionBound](t, bound, `{"sessionId":"`+sessionID+`","turnId":"`+turnID+`","runtimeSessionId":"x","start":"checkpoint"}`, `{"sessionId":"`+sessionID+`","turnId":"`+turnID+`","runtimeSessionId":"x","start":"compaction"}`)
	assertTags[RuntimeSessionBound](t, bound, "session:"+sessionID, "turn:"+turnID)
	assertLoadingRefused[RuntimeSessionBound](t, bound,
		`"start":"new"`, `"start":"fresh"`,
		`"runtimeSessionId":"6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f"`, `"runtimeSessionId":"none"`,
		`"runtimeSessionId":"6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f"`, `"runtimeSessionId":"a b"`,
	)
}
