package start_run

import (
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	agentID   = "00000000-0000-7000-8000-000000000002"
)

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	agent   = storetest.Must(events.ParseSessionID(agentID))
	run     = storetest.Must(events.ParseRunID("00000000-0000-7000-8000-0000000000aa"))
	turn    = storetest.Must(events.ParseTurnID("00000000-0000-7000-8000-0000000000bb"))
	message = storetest.Must(events.ParseMessageID("00000000-0000-7000-8000-0000000000cc"))
)

func TestARunStartsOnceBetweenTurnsUnlessItsAskerIsGone(t *testing.T) {
	requested := events.RunRequested{
		SessionID:    session,
		RunID:        run,
		After:        events.AfterTurnEnded,
		HoldNextTurn: events.NewHold(false),
		Command:      storetest.Must(events.NewRunCommand([]string{"true"})),
		Cwd:          storetest.Must(events.ParseDir("/w")),
	}
	started := events.RunStarted{SessionID: session, RunID: run}
	whole := storetest.Turn(session, turn, message)
	for name, tc := range map[string]struct {
		given []core.Event
		want  string
	}{
		"no turn":                         {[]core.Event{requested}, "run-started.v1"},
		"after the turn":                  {[]core.Event{whole[0], requested, whole[1]}, "run-started.v1"},
		"the session was killed":          {[]core.Event{requested, events.SessionKilled{SessionID: session}}, "run-started.v1"},
		"a turn runs":                     {[]core.Event{requested, whole[0]}, ""},
		"already started":                 {[]core.Event{requested, started}, ""},
		"never requested":                 {nil, ""},
		"its asker was killed in a turn":  {[]core.Event{whole[0], requested, events.SessionKilled{SessionID: agent}}, "the command never started: session " + agentID + " is killed"},
		"its asker was archived":          {[]core.Event{requested, events.SessionArchived{SessionID: agent}}, "the command never started: session " + agentID + " is archived"},
		"started before its asker's kill": {[]core.Event{requested, started, events.SessionKilled{SessionID: agent}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, append([]core.Event{storetest.SessionCreated(sessionID), storetest.SessionCreated(agentID)}, tc.given...)...)
			before := len(storetest.Saved(t, store))

			var began [2]bool
			for i := range began {
				var err error
				if began[i], err = Handle(t.Context(), store, core.SystemActor(), core.NoClient(), Parse(session, run, events.SpawnedBy(agent))); err != nil {
					t.Fatal(err)
				}
			}

			if want := [2]bool{tc.want == "run-started.v1"}; began != want {
				t.Errorf("said it started %v, want %v", began, want)
			}
			got := ""
			for _, e := range storetest.Saved(t, store)[before:] {
				got += e.Type + " " + string(e.Data)
			}
			if !strings.Contains(got, tc.want) || (got == "") != (tc.want == "") || strings.Count(got, "sessionId") > 1 {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
