package events

import "testing"

func TestRateLimitObservedRoundTripsWithExplicitNones(t *testing.T) {
	warning := `{"sessionId":"` + sessionID + `","status":"allowed_warning","limitType":"five_hour","resetsAt":"2026-12-05T13:33:20Z","utilization":0.91}`
	unknown := `{"sessionId":"` + sessionID + `","status":"rejected","limitType":"none","resetsAt":"none","utilization":"none"}`
	assertRoundTrip[RateLimitObserved](t, warning, unknown)
	assertTags[RateLimitObserved](t, warning, "session:"+sessionID)
	assertLoadingRefused[RateLimitObserved](t, warning,
		`"status":"allowed_warning"`, `"status":"warning"`,
		`"resetsAt":"2026-12-05T13:33:20Z"`, `"resetsAt":"tomorrow"`,
		`"resetsAt":"2026-12-05T13:33:20Z"`, `"resetsAt":"2026-12-05T14:33:20+01:00"`,
		`"utilization":0.91`, `"utilization":-1`,
		`"utilization":0.91`, `"utilization":"high"`,
		`"limitType":"five_hour"`, `"limitType":""`,
	)
}
