package events

import (
	"strings"
	"testing"
)

func TestContextReplacedRoundTripsAndIsTaggedWithItsSession(t *testing.T) {
	replaced := `{"sessionId":"` + sessionID + `","upTo":7,"text":"SUMMARY\n","usage":{"inputTokens":0,"outputTokens":0,"cacheReadTokens":0,"cacheCreationTokens":0},"costUsd":0}`
	unknown := `{"sessionId":"` + sessionID + `","upTo":7,"text":"SUMMARY\n","usage":"unknown","costUsd":"unknown"}`
	assertRoundTrip[ContextReplaced](t, replaced, unknown)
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
		func(e *ContextReplaced) { e.Usage = ReplacementUsage{} },
		func(e *ContextReplaced) { e.CostUSD = ReplacementCost{} },
	)
}
