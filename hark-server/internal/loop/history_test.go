package loop

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

func historyTurn(n int) events.TurnID {
	return storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-9000-%012d", 100+n)))
}

// asked is a message and the turn it started, which goes on running unless it is ended.
func asked(n int, text string, ended bool) []core.Event {
	message := storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", n)))
	turn := storetest.Turn(session, historyTurn(n), message)
	if !ended {
		turn = turn[:1]
	}
	return append([]core.Event{storetest.MessageReceived(session, message, text)}, turn...)
}

func TestATranscriptTellsTheFinishedTurnsFromTheLatestReplacementOn(t *testing.T) {
	store := storetest.NewStore(t)
	check := func(when string, all bool, upTo int64, want string) {
		t.Helper()
		got, err := ReadTranscript(t.Context(), store, session, TranscriptOptions{All: all, Fit: true})
		if err != nil || got.Shortened || got.UpTo != upTo || got.Text != want {
			t.Errorf("%s: got %+v, %v; want up to %d %q", when, got, err, upTo, want)
		}
	}
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	storetest.Given(t, store, asked(1, "one", false)...)
	if _, err := ReadTranscript(t.Context(), store, session, TranscriptOptions{}); !errors.As(err, &ErrNoHistory{}) {
		t.Errorf("before the first turn's end: got %v", err)
	}
	storetest.Given(t, store, storetest.TurnEnded(session, historyTurn(1)))
	storetest.Given(t, store, asked(2, "two", true)...)
	const one, two, three = "[message from user] one\n", "[message from user] two\n", "[message from user] three\n"
	check("never replaced", false, 7, one+two)
	storetest.Given(t, store, asked(3, "three", false)...)
	storetest.Given(t, store, storetest.ContextReplaced(session, 4, "SUMMARY\n\n"))
	check("replaced during a turn", false, 7, "SUMMARY\n\n"+two)
	check("all of it", true, 7, one+two)
	storetest.Given(t, store, storetest.TurnEnded(session, historyTurn(3)))
	check("that turn ended", false, 11, "SUMMARY\n\n"+two+three)
	storetest.Given(t, store, storetest.ContextReplaced(session, 12, "ALL"))
	check("nothing since", false, 12, "ALL\n")
	check("as far as the replacement reaches", true, 12, one+two+three)
}

func TestATranscriptEndsWithTheLastTurnThatWasReceived(t *testing.T) {
	store := storetest.NewStore(t)
	lost := func(n int, text string) {
		happened := asked(n, text, true)
		ended := happened[2].(events.TurnEnded)
		ended.Reason, ended.Prompt = events.TurnFailed, events.PromptUnconfirmed
		happened[2] = ended
		storetest.Given(t, store, happened...)
	}
	check := func(when string, upTo int64, want string) {
		t.Helper()
		for _, all := range []bool{false, true} {
			if got, err := ReadTranscript(t.Context(), store, session, TranscriptOptions{All: all}); err != nil || got.UpTo != upTo || got.Text != want {
				t.Errorf("%s, all %v: got %+v, %v; want up to %d %q", when, all, got, err, upTo, want)
			}
		}
	}
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	lost(1, "one")
	if got, err := ReadTranscript(t.Context(), store, session, TranscriptOptions{}); !errors.As(err, &ErrNoHistory{}) {
		t.Errorf("never received: got %+v, %v", got, err)
	}
	storetest.Given(t, store, asked(2, "two", true)...)
	want := "[" + toldAgainNote(events.TurnFailed) + "]\n[message from user] one\n[message from user] two\n"
	check("received later", 7, want)
	lost(3, "three")
	storetest.Given(t, store, asked(4, "four", false)...)
	check("lost since", 7, want)
}

func TestATranscriptIsShortenedOnlyWhenAskedAndTooLongAndThenAReplacement(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	storetest.Given(t, store, checkpointed(t, 1, "REQUEST-1", 60)...)
	storetest.Given(t, store, checkpointed(t, 2, "REQUEST-2", 60)...)
	read := func(options TranscriptOptions) Transcript {
		t.Helper()
		got, err := ReadTranscript(t.Context(), store, session, options)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	whole, fitted := read(TranscriptOptions{}), read(TranscriptOptions{Fit: true})
	if whole.Shortened || len(whole.Text) <= events.MaxReplacementBytes || strings.Contains(whole.Text, "left out") {
		t.Errorf("without fit: shortened %v, %d bytes", whole.Shortened, len(whole.Text))
	}
	// jq -r adds a newline.
	if _, err := events.ParseReplacementText(fitted.Text + "\n"); err != nil || !fitted.Shortened || fitted.UpTo != whole.UpTo {
		t.Errorf("with fit: shortened %v up to %d, %v", fitted.Shortened, fitted.UpTo, err)
	}
	for _, want := range []string{"REQUEST-1\n[left out from here on: ", "final 1\n", "REQUEST-2\n[bash] $ cat 2-0\n", "final 2\n"} {
		if !strings.Contains(fitted.Text, want) {
			t.Errorf("with fit: no %q", want)
		}
	}

	for i := range 90 {
		storetest.Given(t, store, checkpointed(t, 3+i, strings.Repeat("a", 5000), 0)...)
	}
	if got := read(TranscriptOptions{Fit: true}); !got.Shortened || len(got.Text) >= events.MaxReplacementBytes || !strings.HasPrefix(got.Text, "[left out: the ") || !strings.Contains(got.Text, "final 92\n") {
		t.Errorf("many long turns: shortened %v, %d bytes, starting %.80q", got.Shortened, len(got.Text), got.Text)
	}

	text := strings.Repeat("s", events.MaxReplacementBytes)
	storetest.Given(t, store, storetest.ContextReplaced(session, whole.UpTo, text))
	if _, err := ReadTranscript(t.Context(), store, session, TranscriptOptions{Fit: true}); !errors.As(err, &ErrCannotFit{}) {
		t.Errorf("a replacement that leaves no room: got %v", err)
	}
	if got := read(TranscriptOptions{All: true, Fit: true}); !got.Shortened {
		t.Error("all of it wasn't shortened")
	}
}

func TestACheckpointStartsWithTheReplacementFromBeforeItsTurn(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	storetest.Given(t, store, asked(1, "one", true)...)
	storetest.Given(t, store, storetest.ContextReplaced(session, 4, "OLDER"), storetest.ContextReplaced(session, 4, "SUMMARY\n"))
	storetest.Given(t, store, asked(2, "two", true)...)
	storetest.Given(t, store, asked(3, "three", false)...)
	storetest.Given(t, store, storetest.ContextReplaced(session, 9, "MEANWHILE"))
	replaced := func(text string) string {
		return "<conversation-replaced>\n" + replacedNote + "\n\n" + text + "\n</conversation-replaced>"
	}
	for turn, want := range map[int]string{
		2: replaced("SUMMARY"),
		3: replaced("SUMMARY") + "\n\n<conversation-catch-up>\n" + replacedCatchUp + "\n[message from user] two\n</conversation-catch-up>",
	} {
		// The history of an earlier turn ends where it starts.
		if got, err := Checkpoint(t.Context(), store, session, historyTurn(turn)); err != nil || turn == 3 && got != want || !strings.HasPrefix(got, want) {
			t.Errorf("turn %d: got %q, %v; want %q", turn, got, err, want)
		}
	}
}

func TestAReplacementAndTheTurnsAfterItShareTheCheckpointsLimit(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	storetest.Given(t, store, asked(1, "one", true)...)
	text := strings.Repeat("s", events.MaxReplacementBytes)
	storetest.Given(t, store, storetest.ContextReplaced(session, 4, text))
	storetest.Given(t, store, checkpointed(t, 2, "REQUEST-2", 60)...)

	got, err := Checkpoint(t.Context(), store, session, historyTurn(999))

	if err != nil || len(got) > checkpointLimit+4096 {
		t.Errorf("got %d bytes, %v", len(got), err)
	}
	for _, want := range []string{"\n" + text + "\n", shortenedNote + searchAsAbove, "REQUEST-2\n[left out from here on: ", "final 2\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %.80q", want)
		}
	}
}
