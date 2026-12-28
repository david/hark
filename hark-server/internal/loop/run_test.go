package loop

import (
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

const runID = "00000000-0000-7000-9000-0000000000aa"

var holding = events.RunRequested{
	SessionID:    session,
	RunID:        storetest.Must(events.ParseRunID(runID)),
	After:        events.AfterTurnEnded,
	HoldNextTurn: events.NewHold(true),
	Command:      storetest.Must(events.NewRunCommand([]string{"true"})),
	Cwd:          storetest.Must(events.ParseDir("/")),
}

func types(t *testing.T, store *core.EventStore) string {
	t.Helper()
	var names []string
	for _, e := range storetest.Saved(t, store) {
		names = append(names, strings.TrimSuffix(e.Type, ".v1"))
	}
	return strings.Join(names, " ")
}

func TestARunAskedForAsATurnIsAboutToStartWaitsForItsEnd(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := start(t, store, replying)
	// The second send waits for the manager's first pass to end.
	m.wake <- struct{}{}
	m.wake <- struct{}{}
	w := m.newWorker(session, storetest.Must(events.NewTurnID(harktest.IDs()())))
	m.mu.Lock()
	m.workers[session] = w
	m.mu.Unlock()
	message(t, store, 1)
	storetest.Given(t, store, holding)
	for range 3 {
		m.wake <- struct{}{}
	}
	if got := types(t, store); strings.Contains(got, "run-started") {
		t.Fatalf("the run started beside a turn about to start: %s", got)
	}

	m.runTurn(w)
	m.finished(w)
	await(t, store, "run-ended.v1", 1)

	if got, want := types(t, store), "session-created message-received run-requested turn-started turn-ended run-started run-ended"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// The worker of the turn that ended goes away between the pass's look at the first run and its look for turns to start:
// while the second run, whose asker is gone, is failed.
func TestARunStartsBeforeTheNextTurnEvenIfTheLastOnesWorkerLeavesMidPass(t *testing.T) {
	store, arm := gapStore(t)
	agent := storetest.Must(events.ParseSessionID("00000000-0000-7000-8000-000000000002"))
	storetest.Given(t, store, storetest.SessionCreated(sessionID), storetest.SessionCreated(agent.String()))
	m := start(t, store, replying)
	// The second send waits for the manager's first pass to end.
	m.wake <- struct{}{}
	m.wake <- struct{}{}
	w := m.newWorker(session, storetest.Must(events.NewTurnID(harktest.IDs()())))
	waiting, orphan := holding, holding
	waiting.HoldNextTurn, orphan.HoldNextTurn = events.NewHold(false), events.NewHold(false)
	orphan.RunID = storetest.Must(events.ParseRunID("00000000-0000-7000-9000-0000000000bb"))

	// No pass gets by the first run until the lock is free.
	m.mu.Lock()
	m.workers[session] = w
	message(t, store, 1)
	storetest.Given(t, store, waiting)
	err := core.Execute(t.Context(), store, agent.Actor(), core.NoClient(), func() ([]core.Event, error) {
		return []core.Event{orphan, events.SessionArchived{SessionID: agent}}, nil
	})
	arm(func() { m.finished(w) })
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	await(t, store, "turn-ended.v1", 1)
	await(t, store, "run-started.v1", 1)

	if got := types(t, store); strings.Index(got, "run-started") > strings.Index(got, "turn-started") {
		t.Errorf("the run waited for the next turn: %s", got)
	}
}

// A run can be recorded as started without a command, as when the database fails while it answers.
func TestARunThatThisServerDoesNotRunEndsAndFreesTheNextTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	start(t, store, replying)
	message(t, store, 1)
	await(t, store, "turn-ended.v1", 1)

	storetest.Given(t, store, holding, events.RunStarted{SessionID: session, RunID: holding.RunID})
	message(t, store, 2)

	await(t, store, "turn-ended.v1", 2)
	ended := await(t, store, "run-ended.v1", 1)
	if len(ended) != 1 || !strings.Contains(string(ended[0].Data), `"error":"`+runServerStopped+`"`) {
		t.Errorf("got %d ends, the first %s", len(ended), ended[0].Data)
	}
}

func TestACommandIsQuotedForTheShellOnlyWhereItMustBe(t *testing.T) {
	for want, words := range map[string][]string{
		`git push --force`:       {"git", "push", "--force"},
		`env A=b x`:              {"env", "A=b", "x"},
		`'A=b' x`:                {"A=b", "x"},
		`echo '' 'a b' '$HOME'`:  {"echo", "", "a b", "$HOME"},
		`echo 'it'\''s' '~' '#'`: {"echo", "it's", "~", "#"},
		"echo 'a\nb'":            {"echo", "a\nb"},
		"echo 'a\n'":             {"echo", "a\n"},
	} {
		if got := shellCommand(storetest.Must(events.NewRunCommand(words))); got != want {
			t.Errorf("%q: got %s, want %s", words, got, want)
		}
	}
}
