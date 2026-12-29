package loop

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
	"github.com/david/hark/hark-server/internal/processes"
)

// servers is a store that one server after the other runs on. Their runners are only a process that sleeps: what a runner
// does is up to the test.
type servers struct {
	t      *testing.T
	store  *core.EventStore
	starts chan protocol.Start
	newID  func() uuid.UUID
	*Manager
}

func newServers(t *testing.T) *servers {
	t.Helper()
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	s := &servers{t: t, store: store, starts: make(chan protocol.Start, 10), newID: harktest.IDs()}
	s.next()
	return s
}

func (s *servers) next() {
	s.t.Helper()
	if s.Manager != nil {
		s.Detach()
	}
	m := startOn(s.t, Config{
		Store:          s.store,
		NewID:          s.newID,
		Now:            time.Now,
		Log:            slog.New(slog.DiscardHandler),
		StopTimeout:    time.Second,
		ConnectTimeout: 300 * time.Millisecond,
		Launch: func(start protocol.Start, note func(processes.ProcessID) error) (Process, error) {
			cmd := exec.Command("sleep", "600")
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			s.t.Cleanup(func() { cmd.Process.Kill() })
			id, err := processes.Identify(cmd.Process.Pid)
			if err == nil {
				err = note(id)
			}
			s.starts <- start
			return sleeping{cmd}, err
		},
	}, nil)
	s.Manager = m
}

type sleeping struct{ cmd *exec.Cmd }

func (p sleeping) Wait() error { return p.cmd.Wait() }
func (p sleeping) Kill()       { p.cmd.Process.Kill() }

func (s *servers) started() protocol.Start {
	s.t.Helper()
	select {
	case start := <-s.starts:
		return start
	case <-time.After(30 * time.Second):
		s.t.Fatal("no runner was started")
	}
	panic("unreachable")
}

// order returns the next order of the type for a runner that has the turn.
func (s *servers) order(start protocol.Start, has, kind string) protocol.Order {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 30*time.Second)
	defer cancel()
	var got protocol.Order
	found := errors.New("found")
	err := s.Orders(ctx, start.ID, start.Secret, has, func(order protocol.Order) error {
		if order.Type != kind {
			return nil
		}
		got = order
		return found
	})
	if err != found {
		s.t.Fatalf("waiting for the order %s: %v", kind, err)
	}
	return got
}

func (s *servers) record(start protocol.Start, record protocol.Record) error {
	return s.Record(s.t.Context(), start.ID, start.Secret, record)
}

func (s *servers) end(start protocol.Start, turn string, seq int64) {
	s.t.Helper()
	if err := s.record(start, protocol.Record{Seq: seq, Type: protocol.RecordTurnEnded, TurnID: turn, Outcome: &protocol.Outcome{StopReason: "end_turn", Received: true}}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *servers) ended(n int) string {
	s.t.Helper()
	return string(await(s.t, s.store, "turn-ended.v1", n)[n-1].Data)
}

func text(seq int64, turn, text string) protocol.Record {
	return protocol.Record{Seq: seq, Type: protocol.RecordText, TurnID: turn, MessageID: "00000000-0000-7000-9000-000000000200", Text: text}
}

func TestARecordThatComesAgainToTheNextServerIsRecordedOnce(t *testing.T) {
	s := newServers(t)
	message(t, s.store, 1)
	start := s.started()
	turn := s.order(start, "", protocol.OrderTurn).Turn.Input.TurnID
	if err := s.record(start, text(1, turn, "one")); err != nil {
		t.Fatal(err)
	}

	s.next()
	for _, record := range []protocol.Record{text(1, turn, "one"), text(2, turn, "two"), text(2, turn, "two")} {
		if err := s.record(start, record); err != nil {
			t.Fatal(err)
		}
	}
	s.end(start, turn, 3)
	s.next()
	s.end(start, turn, 3)

	storetest.AssertSavedTypes(t, s.store, "session-created.v1", "message-received.v1", "turn-started.v1", "assistant-text-appended.v1", "assistant-text-appended.v1", "turn-ended.v1")
	if ended := s.ended(1); !strings.Contains(ended, `"reason":"completed"`) {
		t.Errorf("the turn ended with %s", ended)
	}
}

func TestARunnerOfTheLastServerGetsNoNewTurn(t *testing.T) {
	s := newServers(t)
	message(t, s.store, 1)
	old := s.started()
	first := s.order(old, "", protocol.OrderTurn).Turn.Input.TurnID
	s.next()
	message(t, s.store, 2)
	s.end(old, first, 1)

	s.order(old, first, protocol.OrderStop)
	if s.order(s.started(), "", protocol.OrderTurn).Turn.Input.TurnID == first {
		t.Error("the new runner got the old turn")
	}
}

func TestATurnThatNeverReachedARunnerIsGivenByTheNextServer(t *testing.T) {
	t.Run("its runner is there", func(t *testing.T) {
		s := newServers(t)
		message(t, s.store, 1)
		start := s.started()
		first := s.order(start, "", protocol.OrderTurn).Turn.Input
		s.next()
		again := s.order(start, "", protocol.OrderTurn).Turn.Input
		if again.TurnID != first.TurnID || again.TurnNumber != 1 || len(again.Messages) != 1 || again.Messages[0].Text != first.Messages[0].Text {
			t.Errorf("got %+v, want %+v", again, first)
		}
	})
	t.Run("it has none", func(t *testing.T) {
		s := newServers(t)
		message(t, s.store, 1)
		start := s.started()
		turn := s.order(start, "", protocol.OrderTurn).Turn.Input.TurnID
		if err := s.record(start, protocol.Record{Seq: 1, Type: protocol.RecordClosed, TurnID: turn}); err != nil {
			t.Fatal(err)
		}
		s.next()
		for {
			next := s.started()
			if next.ID == start.ID {
				continue
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			var got string
			s.Orders(ctx, next.ID, next.Secret, "", func(order protocol.Order) error {
				if order.Turn != nil {
					got = order.Turn.Input.TurnID
					cancel()
				}
				return ctx.Err()
			})
			cancel()
			if got == turn {
				return
			}
		}
	})
}

func TestATurnIsNeverGivenToASecondRunner(t *testing.T) {
	for name, connects := range map[string]bool{"the first one is slow to connect": true, "the first one never connects": false} {
		t.Run(name, func(t *testing.T) {
			s := newServers(t)
			message(t, s.store, 1)
			start := s.started()
			turn := s.order(start, "", protocol.OrderTurn).Turn.Input.TurnID
			open, err := s.store.Queries().ListOpenTurns(t.Context())
			if err != nil || len(open) != 1 || open[0].RunnerID != start.ID {
				t.Fatalf("the runner has the turn before the database says so: %+v, %v", open, err)
			}
			s.next()
			s.next()
			if connects {
				time.Sleep(100 * time.Millisecond)
				ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
				defer cancel()
				s.Orders(ctx, start.ID, start.Secret, turn, func(order protocol.Order) error {
					if order.Type != protocol.OrderWelcome {
						t.Errorf("a runner that has the turn got the order %+v", order)
					}
					return nil
				})
				s.end(start, turn, 1)
			}
			s.ended(1)
			select {
			case second := <-s.starts:
				t.Errorf("a second runner %s was started", second.ID)
			default:
			}
		})
	}
}

func TestATurnInterruptedBeforeAnyRunnerHasItNeverRuns(t *testing.T) {
	s := newServers(t)
	message(t, s.store, 1)
	start := s.started()
	turn := s.order(start, "", protocol.OrderTurn).Turn.Input.TurnID
	s.Detach()
	// As if the server had died while it started the turn's runner.
	err := s.store.Do(t.Context(), func(ctx context.Context, q *core.Queries) error {
		return errors.Join(q.SetOpenTurnRunner(ctx, core.SetOpenTurnRunnerParams{TurnID: turn}),
			q.SetOpenTurnStopped(ctx, core.SetOpenTurnStoppedParams{TurnID: turn, StoppedBy: `{"actor":"user","client":"none"}`}))
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Manager = nil
	s.next()
	if ended := s.ended(1); !strings.Contains(ended, `"reason":"interrupted"`) {
		t.Errorf("the turn ended with %s", ended)
	}
	if len(s.starts) > 0 {
		t.Error("it was given to a new runner")
	}
}

func TestAnInterruptReachesTheTurnAfterARestart(t *testing.T) {
	for name, before := range map[string]bool{"asked for before": true, "asked for after": false} {
		t.Run(name, func(t *testing.T) {
			s := newServers(t)
			message(t, s.store, 1)
			start := s.started()
			turn := s.order(start, "", protocol.OrderTurn).Turn.Input.TurnID
			by := storetest.Must(core.ParseClientLabel("ui"))
			interrupt := func() {
				for deadline := time.Now().Add(30 * time.Second); !s.Interrupt(t.Context(), session, core.UserActor(), by); time.Sleep(time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("no turn to interrupt")
					}
				}
			}
			if before {
				interrupt()
			}
			s.next()
			if !before {
				interrupt()
			}
			if order := s.order(start, turn, protocol.OrderInterrupt); order.TurnID != turn {
				t.Errorf("got %+v, want an interrupt of %s", order, turn)
			}
			s.end(start, turn, 1)
			ended := await(t, s.store, "turn-ended.v1", 1)[0]
			if !strings.Contains(string(ended.Data), `"reason":"interrupted"`) || string(ended.Metadata) != `{"actor":"user","client":"ui"}` {
				t.Errorf("the turn ended with %s by %s", ended.Data, ended.Metadata)
			}
		})
	}
}

func TestATurnFailsWhenItsRunnerIsGoneOrNeverConnects(t *testing.T) {
	for name, tc := range map[string]struct {
		gone bool
		want string
	}{
		"it is gone":        {true, serverStopped},
		"it never connects": {false, "the process that ran the turn died: "},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServers(t)
			message(t, s.store, 1)
			start := s.started()
			turn := s.order(start, "", protocol.OrderTurn).Turn.Input.TurnID
			if err := s.record(start, text(1, turn, "so far")); err != nil {
				t.Fatal(err)
			}
			if tc.gone {
				s.mu.Lock()
				process := s.runners[start.ID].process.(sleeping)
				s.mu.Unlock()
				s.Detach()
				s.Manager = nil
				process.Kill()
				process.cmd.Process.Wait()
			}
			s.next()
			if ended := s.ended(1); !strings.Contains(ended, `"reason":"error","errors":["`+tc.want) || !strings.Contains(ended, `"prompt":"received"`) {
				t.Errorf("the turn ended with %s", ended)
			}
			rows, err := s.store.Queries().ListRunners(t.Context())
			if err != nil || len(rows) > 0 {
				t.Errorf("the database still has %d runners: %v", len(rows), err)
			}
		})
	}
}

func TestAServerStoppedAsItStartsEndsTheTurnsOfTheLastOne(t *testing.T) {
	for name, given := range map[string]bool{"a runner has the turn": true, "no runner has it yet": false} {
		t.Run(name, func(t *testing.T) {
			s := newServers(t)
			message(t, s.store, 1)
			turn := s.order(s.started(), "", protocol.OrderTurn).Turn.Input.TurnID
			s.Detach()
			if !given {
				err := s.store.Do(t.Context(), func(ctx context.Context, q *core.Queries) error {
					return q.SetOpenTurnRunner(ctx, core.SetOpenTurnRunnerParams{TurnID: turn})
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			s.Manager = nil
			s.next()
			s.Stop()

			storetest.AssertSavedTypes(t, s.store, "session-created.v1", "message-received.v1", "turn-started.v1", "turn-ended.v1")
			if t.Failed() {
				return
			}
			if ended := s.ended(1); !strings.Contains(ended, `"reason":"error","errors":["`+serverStopped+`"]`) {
				t.Errorf("the turn ended with %s", ended)
			}
			open, err := s.store.Queries().ListOpenTurns(t.Context())
			if err != nil || len(open) > 0 {
				t.Errorf("the next server would go on with %+v, %v", open, err)
			}
		})
	}
}

func TestATokenHoldsAfterARestartUntilItsSessionIsKilled(t *testing.T) {
	s := newServers(t)
	message(t, s.store, 1)
	start := s.started()
	s.order(start, "", protocol.OrderTurn)
	s.next()
	if id, ok := s.SessionFor(start.Token); !ok || id != session {
		t.Fatalf("the token is of %v, %v", id, ok)
	}
	storetest.Given(t, s.store, events.SessionKilled{SessionID: session})
	s.ended(1)
	s.next()
	if _, ok := s.SessionFor(start.Token); ok {
		t.Error("the token of a killed session still holds")
	}
	tokens, err := s.store.Queries().ListSessionTokens(t.Context())
	if err != nil || len(tokens) > 0 || slices.ContainsFunc(tokens, func(row core.SessionToken) bool { return strings.Contains(string(row.Sum), start.Token) }) {
		t.Errorf("the database still has %d tokens: %v", len(tokens), err)
	}
}
