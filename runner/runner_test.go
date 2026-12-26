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

	"hark/executor"
	"hark/runtimes"
	"hark/runtimes/scripted"
)

// fakeServer gives one turn, then stops the runner. answer is what it says to each record, and may take its time.
type fakeServer struct {
	turn   Turn
	answer func(Record) error
	ended  chan Outcome
}

func (s *fakeServer) Orders(ctx context.Context, _ string, obey func(Order) error) error {
	if err := obey(Order{Type: OrderTurn, Turn: &s.turn}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case outcome := <-s.ended:
		s.ended <- outcome
		return obey(Order{Type: OrderStop})
	}
}

func (s *fakeServer) Record(_ context.Context, record Record) error {
	if record.Type == RecordTurnEnded {
		s.ended <- *record.Outcome
		return nil
	}
	return s.answer(record)
}

// runScript runs a script's first turn, whose commands the shell snippet runs in place of hark mw exec.
func runScript(t *testing.T, script, snippet string, answer func(Record) error) (Outcome, error) {
	t.Helper()
	options, err := Encode(scripted.Options{Script: script})
	if err != nil {
		t.Fatal(err)
	}
	server := &fakeServer{turn: Turn{Input: runtimes.TurnInput{TurnID: "t", TurnNumber: 1}}, answer: answer, ended: make(chan Outcome, 1)}
	err = Run(t.Context(), Start{
		Session:    runtimes.SessionSpec{SessionID: "s", Model: "scripted", Cwd: t.TempDir(), Options: options},
		Middleware: []executor.Entry{{Sh: snippet}},
		MaxOutput:  1 << 10,
	}, scripted.Runtime{}, os.Environ(), slog.New(slog.DiscardHandler), server)
	select {
	case outcome := <-server.ended:
		return outcome, err
	default:
		return Outcome{}, err
	}
}

const oneCommand = `bash {"command":"true","description":"Do nothing"}` + "\nreply done\n"

func TestACommandStartsOnlyOnceTheServerHasRecordedIt(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	snippet := "touch " + ran + `; echo '{"exitCode":0,"stdout":"","stderr":""}'`
	exists := func() bool { _, err := os.Stat(ran); return err == nil }

	var seen []string
	var last int64
	outcome, err := runScript(t, oneCommand, snippet, func(record Record) error {
		seen = append(seen, record.Type)
		if record.Seq != last+1 {
			t.Errorf("record %d came after %d", record.Seq, last)
		}
		last = record.Seq
		if record.Type == RecordToolRequested {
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
	if len(seen) != 5 || seen[0] != RecordToolRequested || seen[1] != RecordProcessStarted || seen[2] != RecordToolCompleted {
		t.Errorf("got records %q", seen)
	}
}

func TestACommandThatIsNotRecordedNeverRuns(t *testing.T) {
	for _, answer := range []error{Refused{"the turn is not open"}, Failed{"the disk is full"}} {
		ran := filepath.Join(t.TempDir(), "ran")
		outcome, err := runScript(t, oneCommand, "touch "+ran, func(record Record) error {
			if record.Type == RecordToolRequested {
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
	if _, err := runScript(t, "reply hi\n", "true", func(Record) error { return gone }); !errors.Is(err, gone) {
		t.Errorf("got %v, want %v", err, gone)
	}
}

func TestWhatARunnerSendsSurvivesTheWireWhateverBytesItHolds(t *testing.T) {
	data, err := Encode(Record{Type: RecordTurnEnded, Outcome: &Outcome{Errors: []string{"bo\xffom"}, StopReason: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	var got Record
	if err := Decode(data, &got); err != nil || got.Outcome.Errors[0] != "bo\uFFFDom" {
		t.Errorf("got %+v, %v", got, err)
	}
	data, err = Encode(Start{TextFlush: 150 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var start Start
	if err := Decode(data, &start); err != nil || start.TextFlush != 150*time.Millisecond {
		t.Errorf("got %+v, %v", start, err)
	}
}

// slowToInterrupt has a turn that ends by itself while an interrupt of it is still on its way.
type slowToInterrupt struct {
	mu      sync.Mutex
	turn    string
	stopped []string
	reached chan struct{}
}

func (s *slowToInterrupt) Open(context.Context, runtimes.SessionSpec, runtimes.Tools) (runtimes.Session, error) {
	return s, nil
}

func (s *slowToInterrupt) Turn(_ context.Context, in runtimes.TurnInput) (<-chan runtimes.Event, error) {
	s.mu.Lock()
	s.turn = in.TurnID
	s.mu.Unlock()
	events := make(chan runtimes.Event)
	go func() {
		defer close(events)
		if in.TurnID == "1" {
			<-s.reached
		}
		events <- runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn"}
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

func (s twoTurns) Orders(_ context.Context, _ string, obey func(Order) error) error {
	for _, id := range []string{"1", "2"} {
		obey(Order{Type: OrderTurn, Turn: &Turn{Input: runtimes.TurnInput{TurnID: id}}})
		if id == "1" {
			// Once it surely runs: until then an interrupt is waited for.
			time.Sleep(100 * time.Millisecond)
			obey(Order{Type: OrderInterrupt, TurnID: "1"})
		}
		<-s.ended
	}
	time.Sleep(400 * time.Millisecond)
	return obey(Order{Type: OrderStop})
}

func (s twoTurns) Record(_ context.Context, record Record) error {
	if record.Type == RecordTurnEnded {
		s.ended <- record.TurnID
	}
	return nil
}

func TestAnInterruptNeverReachesTheTurnAfterItsOwn(t *testing.T) {
	runtime := &slowToInterrupt{reached: make(chan struct{})}
	if err := Run(t.Context(), Start{}, runtime, nil, slog.New(slog.DiscardHandler), twoTurns{runtime, make(chan string)}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(runtime.stopped, "2") {
		t.Error("the interrupt of the first turn stopped the second")
	}
}
