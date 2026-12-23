package events

import "testing"

const (
	turnID         = "00000000-0000-7000-8000-000000000004"
	replyID        = "00000000-0000-7000-8000-000000000005"
	zeroUsage      = `{"inputTokens":0,"outputTokens":0,"cacheReadTokens":0,"cacheCreationTokens":0}`
	someUsage      = `{"inputTokens":100,"outputTokens":20,"cacheReadTokens":80,"cacheCreationTokens":10}`
	scriptAttached = `{"sessionId":"` + sessionID + `","script":"reply done\n"}`
	turnStarted    = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","messageIds":["` + messageID + `","` + replyID + `"]}`
	textAppended   = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","messageId":"` + replyID + `","text":"done"}`
	blankAppended  = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","messageId":"` + replyID + `","text":"\n"}`
	replyCompleted = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","messageId":"` + replyID + `","runtimeMessageId":"scripted-1","model":"opus","usage":` + someUsage + `,"stopReason":"end_turn"}`
	turnCompleted  = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","reason":"completed","errors":[],"stopReason":"end_turn","usage":` + someUsage + `,"contextTokens":190,"runtimeCostUsd":0.03,"costUsd":0.01,"durationMs":1500,"runtimeApiDurationMs":300,"apiDurationMs":100,"prompt":"received"}`
	turnFailed     = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","reason":"error","errors":["boom"],"stopReason":"none","usage":` + zeroUsage + `,"contextTokens":0,"runtimeCostUsd":"none","costUsd":0,"durationMs":0,"runtimeApiDurationMs":"none","apiDurationMs":0,"prompt":"unconfirmed"}`
)

func TestTurnEventsRoundTrip(t *testing.T) {
	assertRoundTrip[ScriptAttached](t, scriptAttached)
	assertRoundTrip[TurnStarted](t, turnStarted)
	assertRoundTrip[AssistantTextAppended](t, textAppended, blankAppended)
	assertRoundTrip[AssistantThinkingAppended](t, textAppended)
	assertRoundTrip[AssistantMessageCompleted](t, replyCompleted)
	assertRoundTrip[TurnEnded](t, turnCompleted, turnFailed)
}

func TestTurnEventsAreTaggedWithTheirSessionAndTurn(t *testing.T) {
	assertTags[ScriptAttached](t, scriptAttached, "session:"+sessionID)
	assertTags[TurnStarted](t, turnStarted, "session:"+sessionID, "turn:"+turnID)
	assertTags[AssistantTextAppended](t, textAppended, "session:"+sessionID, "turn:"+turnID, "message:"+replyID)
	assertTags[AssistantThinkingAppended](t, textAppended, "session:"+sessionID, "turn:"+turnID, "message:"+replyID)
	assertTags[AssistantMessageCompleted](t, replyCompleted, "session:"+sessionID, "turn:"+turnID, "message:"+replyID)
	assertTags[TurnEnded](t, turnCompleted, "session:"+sessionID, "turn:"+turnID)
}

func TestTurnEventsRefuseMalformedProperties(t *testing.T) {
	assertLoadingRefused[ScriptAttached](t, scriptAttached, `"script":"reply done\n"`, `"script":"\n"`)
	assertLoadingRefused[TurnStarted](t, turnStarted,
		`"messageIds":["`+messageID+`","`+replyID+`"]`, `"messageIds":[]`,
		`"messageIds":["`+messageID+`","`+replyID+`"]`, `"messageIds":null`,
		`"messageIds":["`+messageID+`","`+replyID+`"]`, `"messageIds":["x"]`,
	)
	assertLoadingRefused[AssistantTextAppended](t, textAppended,
		`"text":"done"`, `"text":""`,
		`"text":"done"`, `"text":null`,
		`,"text":"done"`, ``,
	)
	assertLoadingRefused[AssistantMessageCompleted](t, replyCompleted,
		`"runtimeMessageId":"scripted-1"`, `"runtimeMessageId":""`,
		`"stopReason":"end_turn"`, `"stopReason":""`,
		`,"stopReason":"end_turn"`, ``,
		`"inputTokens":100,`, ``,
		`"inputTokens":100`, `"inputTokens":-1`,
		`"inputTokens":100`, `"inputTokens":1.5`,
		`"inputTokens":100`, `"inputTokens":null`,
		`"cacheCreationTokens":10`, `"cacheCreationTokens":10,"other":1`,
	)
	assertLoadingRefused[TurnEnded](t, turnCompleted,
		`"reason":"completed"`, `"reason":"done"`,
		`"errors":[]`, `"errors":null`,
		`"errors":[]`, `"errors":[" "]`,
		`"stopReason":"end_turn"`, `"stopReason":""`,
		`"costUsd":0.01`, `"costUsd":-1`,
		`"runtimeCostUsd":0.03`, `"runtimeCostUsd":"some"`,
		`"runtimeCostUsd":0.03`, `"runtimeCostUsd":null`,
		`"runtimeApiDurationMs":300`, `"runtimeApiDurationMs":-1`,
		`,"runtimeApiDurationMs":300`, ``,
		`"durationMs":1500`, `"durationMs":"1500"`,
		`,"apiDurationMs":100`, ``,
		`"prompt":"received"`, `"prompt":"sent"`,
		`,"prompt":"received"`, ``,
	)
}

func TestTurnEventsRefuseZeroProperties(t *testing.T) {
	assertEncodingRefused(t, turnFailed,
		func(e *TurnEnded) { e.Errors = ErrorList{} },
		func(e *TurnEnded) { e.Usage = Usage{} },
		func(e *TurnEnded) { e.CostUSD = CostUSD{} },
		func(e *TurnEnded) { e.RuntimeCostUSD = RuntimeCost{} },
		func(e *TurnEnded) { e.RuntimeAPIDurationMs = RuntimeDuration{} },
		func(e *TurnEnded) { e.DurationMs = Count{} },
		func(e *TurnEnded) { e.Prompt = PromptReceipt{} },
	)
	assertEncodingRefused(t, textAppended,
		func(e *AssistantTextAppended) { e.Text = TextPiece{} },
	)
	assertEncodingRefused(t, replyCompleted,
		func(e *AssistantMessageCompleted) { e.Usage = Usage{} },
		func(e *AssistantMessageCompleted) { e.StopReason = StopReason{} },
	)
}

func TestSessionKilledRoundTripsAndIsTaggedWithItsSession(t *testing.T) {
	killed := `{"sessionId":"` + sessionID + `"}`
	assertRoundTrip[SessionKilled](t, killed)
	assertTags[SessionKilled](t, killed, "session:"+sessionID)
	assertLoadingRefused[SessionKilled](t, killed, `"sessionId":"`+sessionID+`"`, `"sessionId":"x"`)
}
