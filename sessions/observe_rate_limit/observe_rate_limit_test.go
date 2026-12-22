package observe_rate_limit

import (
	"errors"
	"testing"

	"hark/core"
	"hark/events"
	"hark/harktest/storetest"
	"hark/sessions"
)

const sessionID = "00000000-0000-7000-8000-000000000001"

var session = storetest.Must(events.ParseSessionID(sessionID))

func TestARateLimitIsRecordedWithItsResetTimeInUTCAndNoneForWhatIsMissing(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	reset := int64(1796480000)
	for _, command := range []Command{
		storetest.Must(Parse(session, "allowed_warning", "five_hour", &reset, new(0.91))),
		storetest.Must(Parse(session, "rejected", "", nil, nil)),
	} {
		if err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), command); err != nil {
			t.Fatal(err)
		}
	}
	saved := storetest.Saved(t, store)
	for i, want := range []string{
		`{"sessionId":"` + sessionID + `","status":"allowed_warning","limitType":"five_hour","resetsAt":"2026-12-05T14:13:20Z","utilization":0.91}`,
		`{"sessionId":"` + sessionID + `","status":"rejected","limitType":"none","resetsAt":"none","utilization":"none"}`,
	} {
		if got := string(saved[i+1].Data); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestARateLimitAfterTheSessionWasKilledIsRefused(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID), events.SessionKilled{SessionID: session})
	err := Handle(t.Context(), store, core.SystemActor(), core.NoClient(), storetest.Must(Parse(session, "allowed", "five_hour", nil, nil)))
	if !errors.As(err, &sessions.ErrKilled{}) {
		t.Errorf("got %v, want ErrKilled", err)
	}
}
