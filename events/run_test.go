package events

import "testing"

const runID = "00000000-0000-7000-8000-0000000000aa"

func TestTheRunEventsRoundTripAndAreTaggedWithTheirSessionAndRun(t *testing.T) {
	ids := `{"sessionId":"` + sessionID + `","runId":"` + runID + `"`
	tags := []string{"session:" + sessionID, "run:" + runID}

	requested := ids + `,"after":"turn-ended","holdNextTurn":false,"command":["echo","","a b"],"cwd":"/w"}`
	assertRoundTrip[RunRequested](t, requested, ids+`,"after":"turn-ended","holdNextTurn":true,"command":["true"],"cwd":"/w"}`)
	assertTags[RunRequested](t, requested, tags...)
	assertLoadingRefused[RunRequested](t, requested,
		`"after":"turn-ended"`, `"after":"turn-started"`,
		`"holdNextTurn":false`, `"holdNextTurn":0`,
		`"holdNextTurn":false,`, ``,
		`["echo","","a b"]`, `[]`,
		`["echo","","a b"]`, `[" "]`,
		`["echo","","a b"]`, `["echo","\u0000"]`,
		`["echo","","a b"]`, `"echo"`,
		`"/w"`, `"w"`,
	)
	assertEncodingRefused[RunRequested](t, requested,
		func(e *RunRequested) { e.RunID = RunID{} },
		func(e *RunRequested) { e.HoldNextTurn = Hold{} },
		func(e *RunRequested) { e.Command = RunCommand{} },
	)

	started := ids + `}`
	assertRoundTrip[RunStarted](t, started)
	assertTags[RunStarted](t, started, tags...)

	exited := ids + `,"exitCode":0,"error":"none","stdout":"","stderr":""}`
	failed := ids + `,"exitCode":"none","error":"it was stopped","stdout":"","stderr":""}`
	assertRoundTrip[RunEnded](t, exited, failed)
	assertTags[RunEnded](t, exited, tags...)
	assertLoadingRefused[RunEnded](t, exited, `"exitCode":0`, `"exitCode":"some"`, `"exitCode":0`, `"exitCode":256`, `"error":"none"`, `"error":" "`, `"stdout":"",`, ``)
	assertEncodingRefused[RunEnded](t, exited,
		func(e *RunEnded) { e.ExitCode = RunExit{} },
		func(e *RunEnded) { e.Error = RunError{} },
	)
}
