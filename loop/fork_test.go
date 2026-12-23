package loop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"hark/core"
	"hark/events"
	"hark/harktest"
	"hark/harktest/storetest"
	"hark/runtimes"
	"hark/sessions/fork_session"
)

// recordingRuntime reports a runtime session as Claude Code's does, and records how each was opened.
type recordingRuntime struct {
	mu     sync.Mutex
	opened []runtimes.SessionSpec
	bound  int
	// onClose is called when a session is closed, with how it was opened, if set.
	onClose func(runtimes.SessionSpec)
	// crash makes the first turn end without an answer.
	crash bool
}

func (r *recordingRuntime) Open(_ context.Context, spec runtimes.SessionSpec, _ runtimes.Tools) (runtimes.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opened = append(r.opened, spec)
	return &recordingSession{r: r, spec: spec}, nil
}

func (r *recordingRuntime) opens(id string) []runtimes.Resume {
	r.mu.Lock()
	defer r.mu.Unlock()
	var opens []runtimes.Resume
	for _, spec := range r.opened {
		if spec.SessionID == id {
			opens = append(opens, spec.Resume)
		}
	}
	return opens
}

type recordingSession struct {
	r      *recordingRuntime
	spec   runtimes.SessionSpec
	turned bool
}

func (s *recordingSession) Turn(ctx context.Context, _ runtimes.TurnInput) (<-chan runtimes.Event, error) {
	stream := make(chan runtimes.Event, 2)
	defer close(stream)
	resume := s.spec.Resume
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if !s.turned && (resume.RuntimeSessionID == "none" || resume.Start != "") {
		s.r.bound++
		bound := runtimes.Event{Type: runtimes.SessionBound, RuntimeSessionID: fmt.Sprintf("runtime-%d", s.r.bound), Start: resume.Start}
		if resume.Copy {
			bound.CopyOf = resume.RuntimeSessionID
		}
		if resume.RuntimeSessionID == "none" {
			bound.Start = "new"
		}
		stream <- bound
	}
	s.turned = true
	result := runtimes.Event{Type: runtimes.TurnResult, StopReason: "end_turn", Received: !s.r.crash}
	s.r.crash = false
	stream <- result
	return stream, nil
}

func (s *recordingSession) Interrupt(context.Context) error { return nil }

func (s *recordingSession) Close() error {
	if s.r.onClose != nil {
		s.r.onClose(s.spec)
	}
	return nil
}

func startForking(t *testing.T, store *core.EventStore, runtime *recordingRuntime, exitTimeout time.Duration) {
	t.Helper()
	m := Start(t.Context(), Config{
		Store:       store,
		Runtimes:    map[events.RuntimeName]runtimes.Runtime{storetest.Must(events.ParseRuntimeName("scripted")): runtime},
		NewID:       harktest.IDs(),
		Now:         time.Now,
		Log:         slog.New(slog.DiscardHandler),
		ExitTimeout: exitTimeout,
	})
	t.Cleanup(m.Stop)
}

func forkOf(t *testing.T, store *core.EventStore, n int) (events.SessionID, error) {
	t.Helper()
	id := fmt.Sprintf("00000000-0000-7000-a000-%012d", n)
	_, err := fork_session.Handle(t.Context(), store, core.UserActor(), core.NoClient(), storetest.Must(fork_session.Parse(id, session, "", events.NoSpawner())))
	return storetest.Must(events.ParseSessionID(id)), err
}

func say(t *testing.T, store *core.EventStore, to events.SessionID, n int) {
	t.Helper()
	storetest.Given(t, store, storetest.MessageReceived(to, storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", n))), "hi"))
}

func assertOpens(t *testing.T, runtime *recordingRuntime, id string, want ...string) {
	t.Helper()
	var got []string
	for _, o := range runtime.opens(id) {
		got = append(got, fmt.Sprintf("%s start=%s copy=%v", o.RuntimeSessionID, o.Start, o.Copy))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("opened %q, want %q", got, want)
	}
}

func TestOnlyAForkedSessionStartsOnACopyAndOnce(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	runtime := &recordingRuntime{}
	startForking(t, store, runtime, 0)
	for n := range 3 {
		say(t, store, session, n+1)
		await(t, store, "turn-ended.v1", n+1)
	}
	assertOpens(t, runtime, sessionID, "none start= copy=false")
	if _, err := forkOf(t, store, 1); err != nil {
		t.Fatal(err)
	}
	for n := range 3 {
		say(t, store, session, n+4)
		await(t, store, "turn-ended.v1", n+4)
	}
	assertOpens(t, runtime, sessionID, "none start= copy=false", "runtime-1 start=copy copy=true")
	for _, o := range runtime.opens(sessionID) {
		if o.Note != "" {
			t.Errorf("the original was told %q", o.Note)
		}
	}
}

func TestACopyWaitsUntilTheProcessBeforeItIsGoneButNotForever(t *testing.T) {
	for name, forkFirst := range map[string]bool{"the original goes first": false, "the fork goes first": true} {
		t.Run(name, func(t *testing.T) {
			closing, exit := make(chan struct{}, 1), make(chan struct{})
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			runtime := &recordingRuntime{onClose: func(spec runtimes.SessionSpec) {
				if spec.Resume.RuntimeSessionID == "none" {
					closing <- struct{}{}
					<-exit
				}
			}}
			startForking(t, store, runtime, time.Minute)
			var once sync.Once
			leave := func() { once.Do(func() { close(exit) }) }
			t.Cleanup(leave)
			say(t, store, session, 1)
			await(t, store, "turn-ended.v1", 1)
			fork, err := forkOf(t, store, 1)
			if err != nil {
				t.Fatal(err)
			}
			first, second := session, fork
			if forkFirst {
				first, second = fork, session
			}
			say(t, store, first, 2)
			select {
			case <-closing:
			case <-time.After(10 * time.Second):
				t.Fatal("the original's process was not closed")
			}
			say(t, store, second, 3)
			await(t, store, "turn-started.v1", 3)
			time.Sleep(50 * time.Millisecond)
			assertOpens(t, runtime, fork.String())
			assertOpens(t, runtime, sessionID, "none start= copy=false")
			leave()
			await(t, store, "turn-ended.v1", 3)
			assertOpens(t, runtime, fork.String(), "runtime-1 start=copy copy=true")
			assertOpens(t, runtime, sessionID, "none start= copy=false", "runtime-1 start=copy copy=true")
		})
	}
	t.Run("the process hangs", func(t *testing.T) {
		exit := make(chan struct{})
		store := storetest.NewStore(t)
		storetest.Given(t, store, storetest.SessionCreated(sessionID))
		runtime := &recordingRuntime{onClose: func(runtimes.SessionSpec) { <-exit }}
		startForking(t, store, runtime, 50*time.Millisecond)
		t.Cleanup(func() { close(exit) })
		say(t, store, session, 1)
		await(t, store, "turn-ended.v1", 1)
		if _, err := forkOf(t, store, 1); err != nil {
			t.Fatal(err)
		}
		say(t, store, session, 2)
		await(t, store, "turn-ended.v1", 2)
		assertOpens(t, runtime, sessionID, "none start= copy=false", "runtime-1 start=copy copy=true")
	})
}

func TestAForkWaitsForTheProcessOfAnArchivedOriginalAndNobodyElseDoes(t *testing.T) {
	closing, exit := make(chan struct{}, 1), make(chan struct{})
	store := storetest.NewStore(t)
	other := storetest.Must(events.ParseSessionID("00000000-0000-7000-b000-000000000001"))
	storetest.Given(t, store, storetest.SessionCreated(sessionID), storetest.SessionCreated(other.String()))
	runtime := &recordingRuntime{onClose: func(spec runtimes.SessionSpec) {
		if spec.SessionID == sessionID {
			closing <- struct{}{}
			<-exit
		}
	}}
	startForking(t, store, runtime, time.Minute)
	var once sync.Once
	leave := func() { once.Do(func() { close(exit) }) }
	t.Cleanup(leave)
	say(t, store, session, 1)
	await(t, store, "turn-ended.v1", 1)
	fork, err := forkOf(t, store, 1)
	if err != nil {
		t.Fatal(err)
	}
	storetest.Given(t, store, events.SessionArchived{SessionID: session})
	select {
	case <-closing:
	case <-time.After(10 * time.Second):
		t.Fatal("the archived session's process was not closed")
	}
	say(t, store, fork, 2)
	await(t, store, "turn-started.v1", 2)
	say(t, store, other, 3)
	await(t, store, "turn-ended.v1", 2)
	assertOpens(t, runtime, fork.String())
	leave()
	await(t, store, "turn-ended.v1", 3)
	assertOpens(t, runtime, fork.String(), "runtime-1 start=copy copy=true")
}

func TestAForkWithNothingToCopyIsToldWhoItIsUntilItSurelyKnows(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	fork, err := forkOf(t, store, 1)
	if err != nil {
		t.Fatal(err)
	}
	runtime := &recordingRuntime{crash: true}
	newID := harktest.IDs()
	start := func() func() {
		ctx, cancel := context.WithCancel(t.Context())
		m := Start(ctx, Config{Store: store, Runtimes: map[events.RuntimeName]runtimes.Runtime{storetest.Must(events.ParseRuntimeName("scripted")): runtime}, NewID: newID, Now: time.Now, Log: slog.New(slog.DiscardHandler)})
		return func() { cancel(); m.Stop() }
	}
	stop := start()
	say(t, store, fork, 1)
	await(t, store, "turn-ended.v1", 1)
	stop()
	stop = start()
	defer stop()
	say(t, store, fork, 2)
	await(t, store, "turn-ended.v1", 2)
	assertOpens(t, runtime, fork.String(), "none start= copy=false", "none start= copy=false")
	for _, o := range runtime.opens(fork.String()) {
		if !strings.Contains(o.Note, "You are hark session "+fork.String()) {
			t.Errorf("opened with the note %q", o.Note)
		}
	}
}

// Whichever comes first, a turn or a fork, nothing is ever added to a runtime session that a fork was made from.
func TestATurnAndAForkAtTheSameMomentNeverShareARuntimeSession(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	runtime := &recordingRuntime{}
	startForking(t, store, runtime, 0)
	say(t, store, session, 1)
	await(t, store, "turn-ended.v1", 1)
	const rounds = 30
	refused := 0
	for n := range rounds {
		done := make(chan error)
		go func() {
			time.Sleep(time.Duration(n%12) * 200 * time.Microsecond)
			_, err := forkOf(t, store, n+1)
			done <- err
		}()
		say(t, store, session, n+2)
		if err := <-done; errors.As(err, &fork_session.ErrRunning{}) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
		await(t, store, "turn-ended.v1", n+2)
	}
	if refused == 0 || refused == rounds {
		t.Logf("only one order of the race happened: %d of %d forks were refused", refused, rounds)
	}

	var on string
	var written, forkedAt int64
	shared := map[string]bool{}
	for _, e := range storetest.Saved(t, store) {
		switch e.Type {
		case "session-created.v1":
			created := storetest.Must(core.Decode[events.SessionCreated](e.Data))
			if _, forked := created.ForkedFrom.Session(); forked {
				if created.ForkedFrom.Position() < written {
					t.Errorf("the fork at %d was made from %d, before the turn that ended at %d", e.Position, created.ForkedFrom.Position(), written)
				}
				shared[on], forkedAt = true, e.Position
			}
		case "runtime-session-bound.v1":
			on = storetest.Must(core.Decode[events.RuntimeSessionBound](e.Data)).RuntimeSessionID.String()
		case "turn-ended.v1":
			written = e.Position
			if shared[on] {
				t.Errorf("the turn that ended at %d ran on %s, which the fork at %d has too", e.Position, on, forkedAt)
			}
		}
	}
}
