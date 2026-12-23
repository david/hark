package loop

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"hark/core"
	"hark/events"
	"hark/harktest"
	"hark/harktest/storetest"
	"hark/migrations"
	"hark/runtimes"
)

// gapStore is a store that runs a callback once armed, between a command's read and its append.
func gapStore(t *testing.T) (*core.EventStore, func(func())) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hark.db")
	migrated, err := migrations.Open(t.Context(), slog.New(slog.DiscardHandler), path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	migrated.Close()
	c := &gapConnector{driver: migrated.Driver(), dsn: "file:" + path + "?_pragma=busy_timeout(5000)&_txlock=immediate"}
	db := sql.OpenDB(c)
	t.Cleanup(func() { db.Close() })
	return core.NewEventStore(db, harktest.Clock()), func(run func()) { c.armed.Store(&run) }
}

type gapConnector struct {
	driver driver.Driver
	dsn    string
	armed  atomic.Pointer[func()]
}

func (c *gapConnector) Driver() driver.Driver { return c.driver }

func (c *gapConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return gapConn{conn.(sqliteConn), c}, nil
}

type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.SessionResetter
	driver.Validator
}

type gapConn struct {
	sqliteConn
	connector *gapConnector
}

func (c gapConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if run := c.connector.armed.Swap(nil); run != nil {
		(*run)()
	}
	return c.sqliteConn.BeginTx(ctx, opts)
}

func TestATurnEndsWithItsResultWhenACompactionIsDoneAtTheSameMoment(t *testing.T) {
	store, arm := gapStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	cost := 0.5
	start(t, store, func(_ context.Context, in runtimes.TurnInput, out chan<- runtimes.Event) {
		if in.TurnNumber == 1 {
			arm(func() {
				storetest.Given(t, store,
					events.CompactionStarted{SessionID: session, CoversTo: storetest.Must(events.NewLogPosition(1))},
					events.SessionCompacted{SessionID: session, TurnID: events.NoCompactionTurn(), Trigger: events.CompactedManual, PreTokens: storetest.Must(events.NewCount(1)), Fork: events.CompactedInFork(events.Fork{
						RuntimeSessionID: storetest.Must(events.ParseRuntimeSessionID("fork")),
						Usage:            events.NoUsage(),
						CostUSD:          storetest.Must(events.NewCostUSD(0)),
						RuntimeCostUSD:   events.NoRuntimeCost(),
					})})
			})
		}
		out <- runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn", RuntimeCostUSD: &cost}
	})

	message(t, store, 1)
	await(t, store, "turn-ended.v1", 1)
	message(t, store, 2)
	await(t, store, "turn-ended.v1", 2)

	var types []string
	for _, e := range storetest.Saved(t, store) {
		types = append(types, strings.TrimSuffix(e.Type, ".v1"))
	}
	if got, want := strings.Join(types, " "), "session-created message-received turn-started compaction-started session-compacted turn-ended message-received turn-started turn-ended"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	first := string(await(t, store, "turn-ended.v1", 2)[0].Data)
	if !strings.Contains(first, `"reason":"completed","errors":[],"stopReason":"end_turn"`) || !strings.Contains(first, `"costUsd":0.5`) {
		t.Errorf("the first turn ended with %s", first)
	}
}

func TestATurnEndThatCannotBeRecordedIsRecordedAsAFailure(t *testing.T) {
	cost := math.NaN()
	for name, tc := range map[string]struct {
		result runtimes.Event
		want   string
		prompt string
	}{
		"text that isn't UTF-8": {runtimes.Event{Type: runtimes.TurnResult, StopReason: "none", Errors: []string{"bo\xffom"}}, `"reason":"error","errors":["bo�om\nthe turn's end could not be recorded as it was: `, "unconfirmed"},
		"a cost no turn has":    {runtimes.Event{Type: runtimes.TurnResult, Received: true, StopReason: "end_turn", RuntimeCostUSD: &cost}, `"reason":"error","errors":["the turn's end could not be recorded as it was: `, "received"},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			start(t, store, func(_ context.Context, in runtimes.TurnInput, out chan<- runtimes.Event) {
				if in.TurnNumber == 1 {
					out <- tc.result
					return
				}
				out <- runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn"}
			})

			message(t, store, 1)
			first := string(await(t, store, "turn-ended.v1", 1)[0].Data)
			message(t, store, 2)
			second := string(await(t, store, "turn-ended.v1", 2)[1].Data)

			if !strings.Contains(first, tc.want) || !strings.Contains(first, `"runtimeCostUsd":"none"`) || !strings.Contains(first, `"prompt":"`+tc.prompt+`"`) {
				t.Errorf("the first turn ended with %s", first)
			}
			if !strings.Contains(second, `"reason":"completed"`) {
				t.Errorf("the second turn ended with %s", second)
			}
		})
	}
}

type compactingRuntime struct {
	fakeRuntime
	err error
}

func (r compactingRuntime) Compact(context.Context, runtimes.SessionSpec) (runtimes.Compaction, error) {
	return runtimes.Compaction{}, r.err
}

func TestACompactionFailureThatCannotBeRecordedIsRecordedSimply(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	startWith(t, store, compactingRuntime{fakeRuntime{turn: replying}, errors.New("bo\xffom")})
	message(t, store, 1)
	await(t, store, "turn-ended.v1", 1)

	storetest.Given(t, store, events.CompactionRequested{SessionID: session})
	await(t, store, "compaction-failed.v1", 1)
	storetest.Given(t, store, events.CompactionRequested{SessionID: session})

	for _, failed := range await(t, store, "compaction-failed.v1", 2) {
		if !strings.Contains(string(failed.Data), `"error":"bo�om\nthe compaction's end could not be recorded as it was: `) {
			t.Errorf("got %s", failed.Data)
		}
	}
}

type countingLog struct {
	slog.Handler
	lines *atomic.Int64
}

func (l countingLog) Enabled(context.Context, slog.Level) bool { return true }

func (l countingLog) Handle(context.Context, slog.Record) error { l.lines.Add(1); return nil }

func TestATurnThatCanNeverStartIsNotTriedNonstop(t *testing.T) {
	store := storetest.NewStore(t)
	var lines atomic.Int64
	m := Start(t.Context(), Config{Store: store, NewID: harktest.IDs(), Now: time.Now, Log: slog.New(countingLog{slog.DiscardHandler, &lines})})
	t.Cleanup(m.Stop)

	message(t, store, 1)
	for deadline := time.Now().Add(30 * time.Second); lines.Load() == 0 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)

	if got := lines.Load(); got != 1 {
		t.Errorf("%d failures were logged, want 1", got)
	}
}

func storageError(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := storetest.NewStore(t).Read(ctx, core.Query{{}}, 0, 0)
	if !errors.As(err, &core.StorageError{}) || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want a storage error", err)
	}
	return err
}

func TestRecordingTriesAgainUntilItWorksOrCannot(t *testing.T) {
	failed, never := storageError(t), errors.New("never")
	for name, tc := range map[string]struct {
		errs []error
		want error
		took time.Duration
	}{
		"conflicts are retried at once":       {[]error{core.ErrConflict, core.ErrConflict, nil}, nil, 0},
		"pauses double":                       {[]error{failed, failed, failed, nil}, nil, 1750 * time.Millisecond},
		"up to a limit":                       {[]error{failed, failed, failed, failed, failed, failed, failed, failed, failed, nil}, nil, (250 + 500 + 1000 + 2000 + 4000 + 8000 + 16000 + 30000 + 30000) * time.Millisecond},
		"any other error goes to the caller":  {[]error{failed, never}, never, 250 * time.Millisecond},
		"a conflict doesn't reset the pauses": {[]error{failed, core.ErrConflict, failed, nil}, nil, 750 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &Manager{cfg: Config{Log: slog.New(slog.DiscardHandler)}}
				began, n := time.Now(), 0
				err := m.record(t.Context(), func(context.Context) error { n++; return tc.errs[n-1] })
				if err != tc.want || n != len(tc.errs) || time.Since(began) != tc.took {
					t.Errorf("got %v after %d attempts and %s, want %v after %d and %s", err, n, time.Since(began), tc.want, len(tc.errs), tc.took)
				}
			})
		})
	}
}

func TestStoppingWakesARetryForOneLastAttempt(t *testing.T) {
	failed := storageError(t)
	synctest.Test(t, func(t *testing.T) {
		m := &Manager{cfg: Config{Log: slog.New(slog.DiscardHandler)}}
		stop, cancel := context.WithCancel(t.Context())
		began, n := time.Now(), 0
		time.AfterFunc(300*time.Millisecond, cancel)
		err := m.record(stop, func(ctx context.Context) error {
			if n++; ctx.Err() != nil {
				t.Errorf("attempt %d got a context that had ended", n)
			}
			return failed
		})
		if err != failed || n != 3 || time.Since(began) != 300*time.Millisecond {
			t.Errorf("got %v after %d attempts and %s, want the failure after 3 and 300ms", err, n, time.Since(began))
		}
	})
}
