package events

import "testing"

func TestRuntimeSessionBoundRoundTripsAndIsTaggedWithItsSessionAndTurn(t *testing.T) {
	sample := func(id, start, copyOf string) string {
		return `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","runtimeSessionId":"` + id + `","start":"` + start + `","copyOf":"` + copyOf + `"}`
	}
	bound := sample("6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f", "new", "none")
	assertRoundTrip[RuntimeSessionBound](t, bound, sample("x", "checkpoint", "none"), sample("x", "replacement", "none"), sample("x", "replacement", "y"), sample("x", "copy", "y"))
	assertTags[RuntimeSessionBound](t, bound, "session:"+sessionID, "turn:"+turnID)
	assertLoadingRefused[RuntimeSessionBound](t, bound,
		`"start":"new"`, `"start":"fresh"`,
		`"runtimeSessionId":"6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f"`, `"runtimeSessionId":"none"`,
		`"runtimeSessionId":"6d0c0a5e-1f2b-4c3d-8e9f-0a1b2c3d4e5f"`, `"runtimeSessionId":"a b"`,
		`"copyOf":"none"`, `"copyOf":"a b"`,
		`"copyOf":"none"`, `"copyOf":""`,
		`,"copyOf":"none"`, ``,
	)
	assertEncodingRefused(t, bound, func(e *RuntimeSessionBound) { e.CopyOf = CopySource{} })
}
