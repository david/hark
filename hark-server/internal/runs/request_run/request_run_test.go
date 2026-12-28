package request_run

import (
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	sessionID = "00000000-0000-7000-8000-000000000001"
	agentID   = "00000000-0000-7000-8000-000000000002"
)

var (
	session = storetest.Must(events.ParseSessionID(sessionID))
	agent   = storetest.Must(events.ParseSessionID(agentID))
	run     = storetest.Must(events.ParseRunID("00000000-0000-7000-8000-0000000000aa"))
	cwd     = storetest.Must(events.ParseDir("/w"))
)

func TestARequestIsRecordedOrRefusedWithNothingRecorded(t *testing.T) {
	both := []core.Event{storetest.SessionCreated(sessionID), storetest.SessionCreated(agentID)}
	with := func(more ...core.Event) []core.Event { return append(both[:2:2], more...) }
	for name, tc := range map[string]struct {
		given []core.Event
		asker events.Spawner
		want  error
	}{
		"by the user":           {both, events.NoSpawner(), nil},
		"by an agent":           {both, events.SpawnedBy(agent), nil},
		"by the session itself": {both, events.SpawnedBy(session), nil},
		"unarchived":            {with(events.SessionArchived{SessionID: agent}, events.SessionUnarchived{SessionID: agent}), events.SpawnedBy(agent), nil},
		"missing":               {nil, events.NoSpawner(), sessions.ErrNotFound{SessionID: session}},
		"killed":                {with(events.SessionKilled{SessionID: session}), events.NoSpawner(), sessions.ErrKilled{SessionID: session}},
		"archived":              {with(events.SessionArchived{SessionID: session}), events.NoSpawner(), sessions.ErrArchived{SessionID: session}},
		"by a killed agent":     {with(events.SessionKilled{SessionID: agent}), events.SpawnedBy(agent), sessions.ErrKilled{SessionID: agent}},
		"by an archived agent":  {with(events.SessionArchived{SessionID: agent}), events.SpawnedBy(agent), sessions.ErrArchived{SessionID: agent}},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, tc.given...)

			position, err := Handle(t.Context(), store, core.UserActor(), core.NoClient(), storetest.Must(Parse(session, run, "turn-ended", true, []string{"echo", "hi"}, cwd, tc.asker)))

			if err != tc.want {
				t.Errorf("got %v, want %v", err, tc.want)
			}
			saved := storetest.Saved(t, store)[len(tc.given):]
			if tc.want != nil {
				if len(saved) != 0 {
					t.Errorf("recorded %s", saved[0].Data)
				}
				return
			}
			want := `{"sessionId":"` + sessionID + `","runId":"` + run.String() + `","after":"turn-ended","holdNextTurn":true,"command":["echo","hi"],"cwd":"/w"}`
			if len(saved) != 1 || string(saved[0].Data) != want || saved[0].Position != position {
				t.Errorf("got %+v at %d, want %s", saved, position, want)
			}
		})
	}
}

func TestOnlyAKnownMomentAndACommandParse(t *testing.T) {
	for _, tc := range []struct {
		after string
		words []string
	}{{"turn-started", []string{"echo"}}, {"", []string{"echo"}}, {"turn-ended", nil}} {
		if _, err := Parse(session, run, tc.after, false, tc.words, cwd, events.NoSpawner()); err == nil {
			t.Errorf("parsed %q %q, want an error", tc.after, tc.words)
		}
	}
}
