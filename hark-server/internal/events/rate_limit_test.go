package events

import "testing"

func TestRateLimitObservedRoundTripsWithEveryWindowOrNone(t *testing.T) {
	both := `{"sessionId":"` + sessionID + `","windows":[{"name":"five_hour","utilization":0.91,"resetsAt":"2026-12-05T13:33:20Z"},{"name":"seven_day","utilization":0,"resetsAt":"2026-12-09T13:33:20Z"}]}`
	unknown := `{"sessionId":"` + sessionID + `","windows":[{"name":"seven_day","utilization":"none","resetsAt":"none"}]}`
	none := `{"sessionId":"` + sessionID + `","windows":[]}`
	assertRoundTrip[RateLimitObserved](t, both, unknown, none)
	assertTags[RateLimitObserved](t, both, "session:"+sessionID)
	assertLoadingRefused[RateLimitObserved](t, both,
		`"resetsAt":"2026-12-05T13:33:20Z"`, `"resetsAt":"tomorrow"`,
		`"resetsAt":"2026-12-05T13:33:20Z"`, `"resetsAt":"2026-12-05T14:33:20+01:00"`,
		`"utilization":0.91`, `"utilization":-1`,
		`"utilization":0.91`, `"utilization":"high"`,
		`"utilization":0.91,`, ``,
		`"name":"five_hour"`, `"name":""`,
		`"name":"five_hour"`, `"name":"seven_day"`,
	)
	assertLoadingRefused[RateLimitObserved](t, none, `"windows":[]`, `"windows":null`, `,"windows":[]`, ``)
}
