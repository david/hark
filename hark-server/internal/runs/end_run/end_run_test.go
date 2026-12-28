package end_run

import (
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	runID     = "00000000-0000-7000-8000-0000000000aa"
)

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	run     = storetest.Must(events.ParseRunID(runID))
)

func TestAStartedRunEndsOnceWithItsExitCodeOrAnError(t *testing.T) {
	ids := `{"sessionId":"` + sessionID + `","runId":"` + runID + `",`
	for want, outcome := range map[string]Outcome{
		ids + `"exitCode":0,"error":"none","stdout":"","stderr":""}`:                {},
		ids + `"exitCode":3,"error":"none","stdout":"out","stderr":"err"}`:          {ExitCode: 3, Stdout: "out", Stderr: "err"},
		ids + `"exitCode":"none","error":"it was stopped","stdout":"","stderr":""}`: {Error: "it was stopped"},
	} {
		store := storetest.NewStore(t)
		end := func(outcome Outcome) {
			t.Helper()
			if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), storetest.Must(Parse(session, run, outcome))); err != nil {
				t.Fatal(err)
			}
		}

		end(outcome)
		storetest.Given(t, store, events.RunStarted{SessionID: session, RunID: run})
		end(outcome)
		end(Outcome{Error: "too late"})

		if saved := storetest.Saved(t, store); len(saved) != 2 || string(saved[1].Data) != want {
			t.Errorf("got %d events, the last %s; want 2 and %s", len(saved), saved[len(saved)-1].Data, want)
		}
	}
}
