package loop

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"hark/events"
	"hark/executor"
	"hark/harktest"
	"hark/harktest/storetest"
	"hark/runtimes"
)

// earlyCloser breaks the Turn contract: it closes its channel while its bash call still runs.
type earlyCloser struct{}

func (earlyCloser) Open(_ context.Context, _ runtimes.SessionSpec, tools runtimes.Tools) (runtimes.Session, error) {
	return earlySession{tools}, nil
}

type earlySession struct{ tools runtimes.Tools }

func (s earlySession) Turn(ctx context.Context, _ runtimes.TurnInput) (<-chan runtimes.Event, error) {
	out := make(chan runtimes.Event)
	started := make(chan struct{})
	go func() {
		close(started)
		s.tools.Bash(ctx, runtimes.BashCall{Command: "echo hi", Description: "Say hi"})
	}()
	go func() {
		defer close(out)
		<-started
		time.Sleep(50 * time.Millisecond)
		out <- runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn"}
	}()
	return out, nil
}

func (earlySession) Interrupt(context.Context) error { return nil }
func (earlySession) Close() error                    { return nil }

func TestABashResultIsRecordedBeforeTheTurnEndsEvenIfTheRuntimeClosesFirst(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	m := Start(t.Context(), Config{
		Store:      store,
		Runtimes:   map[events.RuntimeName]runtimes.Runtime{storetest.Must(events.ParseRuntimeName("scripted")): earlyCloser{}},
		NewID:      harktest.IDs(),
		Now:        time.Now,
		Log:        slog.New(slog.DiscardHandler),
		Middleware: []executor.Entry{{Sh: `sleep 0.5; echo '{"exitCode":0,"stdout":"hi\n","stderr":""}'`}},
		MaxOutput:  1 << 20,
	})
	t.Cleanup(m.Stop)
	message(t, store, 1)

	await(t, store, "turn-ended.v1", 1)

	storetest.AssertSavedTypes(t, store, "session-created.v1", "message-received.v1", "turn-started.v1",
		"tool-call-requested.v1", "tool-call-completed.v1", "turn-ended.v1")
}
