package events

import "testing"

const (
	toolCallID    = "00000000-0000-7000-8000-000000000006"
	callRequested = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","toolCallId":"` + toolCallID + `","command":"pwd","description":"Show the directory","env":{"A":"1","B":""},"stdin":""}`
	bareRequest   = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","toolCallId":"` + toolCallID + `","command":"cat","description":"Echo the input","env":{},"stdin":"in\n"}`
	callCompleted = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","toolCallId":"` + toolCallID + `","exitCode":0,"stdout":"","stderr":""}`
	callFailed    = `{"sessionId":"` + sessionID + `","turnId":"` + turnID + `","toolCallId":"` + toolCallID + `","exitCode":3,"stdout":"out","stderr":"err\n"}`
)

func TestToolCallEventsRoundTrip(t *testing.T) {
	assertRoundTrip[ToolCallRequested](t, callRequested, bareRequest)
	assertRoundTrip[ToolCallCompleted](t, callCompleted, callFailed)
}

func TestToolCallEventsAreTaggedWithTheirSessionTurnAndCall(t *testing.T) {
	assertTags[ToolCallRequested](t, callRequested, "session:"+sessionID, "turn:"+turnID, "toolCall:"+toolCallID)
	assertTags[ToolCallCompleted](t, callCompleted, "session:"+sessionID, "turn:"+turnID, "toolCall:"+toolCallID)
}

func TestToolCallEventsRefuseMalformedProperties(t *testing.T) {
	assertLoadingRefused[ToolCallRequested](t, callRequested,
		`"command":"pwd"`, `"command":" "`,
		`"description":"Show the directory"`, `"description":""`,
		`"description":"Show the directory"`, `"description":"   "`,
		`,"description":"Show the directory"`, ``,
		`"env":{"A":"1","B":""}`, `"env":null`,
		`"env":{"A":"1","B":""}`, `"env":{"A=B":"1"}`,
		`"env":{"A":"1","B":""}`, `"env":{"A":1}`,
		`,"stdin":""`, ``,
	)
	assertLoadingRefused[ToolCallCompleted](t, callCompleted,
		`"exitCode":0`, `"exitCode":256`,
		`"exitCode":0`, `"exitCode":-1`,
		`"exitCode":0`, `"exitCode":null`,
		`,"stderr":""`, ``,
	)
}

func TestToolCallEventsRefuseZeroProperties(t *testing.T) {
	assertEncodingRefused(t, bareRequest,
		func(e *ToolCallRequested) { e.Description = Description{} },
		func(e *ToolCallRequested) { e.Env = Env{} },
		func(e *ToolCallRequested) { e.Stdin = Text{} },
	)
	assertEncodingRefused(t, callCompleted,
		func(e *ToolCallCompleted) { e.ExitCode = ExitCode{} },
		func(e *ToolCallCompleted) { e.Stdout = Text{} },
	)
}
