package events

import (
	"strings"
	"testing"
)

func TestContextReplacedRoundTripsAndIsTaggedWithItsSession(t *testing.T) {
	replaced := `{"sessionId":"` + sessionID + `","upTo":7,"content":{"text":"SUMMARY\n"},"usage":{"inputTokens":0,"outputTokens":0,"cacheReadTokens":0,"cacheCreationTokens":0},"costUsd":0}`
	unknown := `{"sessionId":"` + sessionID + `","upTo":7,"content":{"text":"SUMMARY\n"},"usage":"unknown","costUsd":"unknown"}`
	handedOver := `{"sessionId":"` + sessionID + `","upTo":7,"content":{"runtimeSessionId":"RID"},"usage":"unknown","costUsd":"unknown"}`
	assertRoundTrip[ContextReplaced](t, replaced, unknown, handedOver)
	assertLoadingRefused[ContextReplaced](t, handedOver,
		`"runtimeSessionId":"RID"`, ``,
		`"runtimeSessionId":"RID"`, `"runtimeSessionId":"none"`,
		`"runtimeSessionId":"RID"`, `"runtimeSessionId":"RID","text":"SUMMARY"`,
		`"runtimeSessionId":"RID"`, `"runtimeSessionId":"RID","other":1`,
	)
	assertTags[ContextReplaced](t, unknown, "session:"+sessionID)
	assertLoadingRefused[ContextReplaced](t, unknown,
		`"upTo":7`, `"upTo":0`,
		`SUMMARY\n`, ` \n`,
		`SUMMARY\n`, strings.Repeat("x", MaxReplacementBytes+1),
		`"usage":"unknown"`, `"usage":"none"`,
		`"costUsd":"unknown"`, `"costUsd":"none"`,
		`,"costUsd":"unknown"`, ``,
		`"usage":"unknown",`, ``,
	)
	assertEncodingRefused[ContextReplaced](t, unknown,
		func(e *ContextReplaced) { e.Content = ReplacementContent{} },
		func(e *ContextReplaced) { e.Usage = ReplacementUsage{} },
		func(e *ContextReplaced) { e.CostUSD = ReplacementCost{} },
	)
}
