package runner

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/david/hark/hark-runner/protocol"
)

// fakeServer gives one turn, then stops the runner. answer is what it says to each record, and may take its time.
type fakeServer struct {
	turn   protocol.Turn
	answer func(protocol.Record) error
	ended  chan protocol.Outcome
}

func (s *fakeServer) Orders(ctx context.Context, _ string, obey func(protocol.Order) error) error {
	if err := obey(protocol.Order{Type: protocol.OrderTurn, Turn: &s.turn}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case outcome := <-s.ended:
		s.ended <- outcome
		return obey(protocol.Order{Type: protocol.OrderStop})
	}
}

func (s *fakeServer) Record(_ context.Context, record protocol.Record) error {
	if record.Type == protocol.RecordTurnEnded {
		s.ended <- *record.Outcome
		return nil
	}
	return s.answer(record)
}

// replier is a runtime whose turn runs a command, if any, and then says done. It fails if hark can't run the command.
type replier struct {
	command string
	host    Host
}

func (r replier) Open(_ context.Context, _ protocol.Session, host Host) (Session, error) {
	r.host = host
	return r, nil
}

func (r replier) Turn(ctx context.Context, _ protocol.TurnInput) (<-chan Event, error) {
	events := make(chan Event)
	go func() {
		defer close(events)
		if r.command != "" {
			if _, err := r.host.Bash(ctx, protocol.BashCall{Command: r.command, Description: "Run it"}); err != nil {
				events <- Event{Type: TurnResult, Errors: []string{err.Error()}}
				return
			}
		}
		events <- Event{Type: TextDelta, CallID: "1", Kind: KindText, Text: "done"}
		events <- Event{Type: MessageCompleted, CallID: "1"}
		events <- Event{Type: TurnResult, StopReason: "end_turn"}
	}()
	return events, nil
}

func (replier) Interrupt(context.Context) error { return nil }

func (replier) Close() error { return nil }

// runTurn runs a turn with the command, which the shell snippet runs in place of hark-server mw exec.
func runTurn(t *testing.T, command, snippet string, answer func(protocol.Record) error) (protocol.Outcome, error) {
	t.Helper()
	server := &fakeServer{turn: protocol.Turn{Input: protocol.TurnInput{TurnID: "t", TurnNumber: 1}}, answer: answer, ended: make(chan protocol.Outcome, 1)}
	err := Run(t.Context(), protocol.Start{
		Session:    protocol.Session{SessionID: "s", Cwd: t.TempDir()},
		Middleware: []protocol.Middleware{{Sh: snippet}},
		MaxOutput:  1 << 10,
	}, replier{command: command}, os.Environ(), slog.New(slog.DiscardHandler), server)
	select {
	case outcome := <-server.ended:
		return outcome, err
	default:
		return protocol.Outcome{}, err
	}
}

func TestACommandStartsOnlyOnceTheServerHasRecordedIt(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	snippet := "touch " + ran + `; echo '{"exitCode":0,"stdout":"","stderr":""}'`
	exists := func() bool { _, err := os.Stat(ran); return err == nil }

	var seen []string
	var last int64
	outcome, err := runTurn(t, "true", snippet, func(record protocol.Record) error {
		seen = append(seen, record.Type)
		if record.Seq != last+1 {
			t.Errorf("record %d came after %d", record.Seq, last)
		}
		last = record.Seq
		if record.Type == protocol.RecordToolRequested {
			time.Sleep(200 * time.Millisecond)
			if exists() {
				t.Error("the command ran before the server answered")
			}
		}
		return nil
	})
	if err != nil || len(outcome.Errors) > 0 || !exists() {
		t.Errorf("got %+v, %v, and the command ran: %v", outcome, err, exists())
	}
	if len(seen) != 5 || seen[0] != protocol.RecordToolRequested || seen[1] != protocol.RecordProcessStarted || seen[2] != protocol.RecordToolCompleted {
		t.Errorf("got records %q", seen)
	}
}

func TestACommandThatIsNotRecordedNeverRuns(t *testing.T) {
	for _, answer := range []error{protocol.Refused{Reason: "the turn is not open"}, protocol.Failed{Reason: "the disk is full"}} {
		ran := filepath.Join(t.TempDir(), "ran")
		outcome, err := runTurn(t, "true", "touch "+ran, func(record protocol.Record) error {
			if record.Type == protocol.RecordToolRequested {
				return answer
			}
			return nil
		})
		if err != nil || len(outcome.Errors) != 1 || outcome.Errors[0] != answer.Error() {
			t.Errorf("got %+v, %v, want the error %q", outcome, err, answer)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Errorf("%v: the command ran", answer)
		}
	}
}

func TestARunnerWhoseServerIsGoneEnds(t *testing.T) {
	gone := errors.New("connection refused")
	if _, err := runTurn(t, "", "true", func(protocol.Record) error { return gone }); !errors.Is(err, gone) {
		t.Errorf("got %v, want %v", err, gone)
	}
}

func TestWhatARunnerSendsSurvivesTheWireWhateverBytesItHolds(t *testing.T) {
	data, err := protocol.Encode(protocol.Record{Type: protocol.RecordTurnEnded, Outcome: &protocol.Outcome{Errors: []string{"bo\xffom"}, StopReason: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.Record
	if err := protocol.Decode(data, &got); err != nil || got.Outcome.Errors[0] != "bo\uFFFDom" {
		t.Errorf("got %+v, %v", got, err)
	}
}

// slowToInterrupt has a turn that ends by itself while an interrupt of it is still on its way.
type slowToInterrupt struct {
	mu      sync.Mutex
	turn    string
	stopped []string
	reached chan struct{}
}

func (s *slowToInterrupt) Open(context.Context, protocol.Session, Host) (Session, error) {
	return s, nil
}

func (s *slowToInterrupt) Turn(_ context.Context, in protocol.TurnInput) (<-chan Event, error) {
	s.mu.Lock()
	s.turn = in.TurnID
	s.mu.Unlock()
	events := make(chan Event)
	go func() {
		defer close(events)
		if in.TurnID == "1" {
			<-s.reached
		}
		events <- Event{Type: TurnResult, StopReason: "end_turn"}
	}()
	return events, nil
}

func (s *slowToInterrupt) Interrupt(ctx context.Context) error {
	close(s.reached)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = append(s.stopped, s.turn)
	return nil
}

func (s *slowToInterrupt) Close() error { return nil }

// twoTurns interrupts the first turn while it runs, and gives the second once the first has ended.
type twoTurns struct {
	runtime *slowToInterrupt
	ended   chan string
}

func (s twoTurns) Orders(_ context.Context, _ string, obey func(protocol.Order) error) error {
	for _, id := range []string{"1", "2"} {
		obey(protocol.Order{Type: protocol.OrderTurn, Turn: &protocol.Turn{Input: protocol.TurnInput{TurnID: id}}})
		if id == "1" {
			// Once it surely runs: until then an interrupt is waited for.
			time.Sleep(100 * time.Millisecond)
			obey(protocol.Order{Type: protocol.OrderInterrupt, TurnID: "1"})
		}
		<-s.ended
	}
	time.Sleep(400 * time.Millisecond)
	return obey(protocol.Order{Type: protocol.OrderStop})
}

func (s twoTurns) Record(_ context.Context, record protocol.Record) error {
	if record.Type == protocol.RecordTurnEnded {
		s.ended <- record.TurnID
	}
	return nil
}

func TestAnInterruptNeverReachesTheTurnAfterItsOwn(t *testing.T) {
	runtime := &slowToInterrupt{reached: make(chan struct{})}
	if err := Run(t.Context(), protocol.Start{}, runtime, nil, slog.New(slog.DiscardHandler), twoTurns{runtime, make(chan string)}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(runtime.stopped, "2") {
		t.Error("the interrupt of the first turn stopped the second")
	}
}
