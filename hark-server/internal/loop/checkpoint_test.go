package loop

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/storetest"
)

func TestTheCheckpointIsTheHistoryBeforeTheTurnWithCutOffRepliesMarked(t *testing.T) {
	store := storetest.NewStore(t)
	id := func(n string) string { return "00000000-0000-7000-9000-" + n }
	turn1 := storetest.Must(events.ParseTurnID(id("000000000011")))
	turn2 := storetest.Must(events.ParseTurnID(id("000000000012")))
	current := storetest.Must(events.ParseTurnID(id("000000000013")))
	msg := func(n string) events.MessageID { return storetest.Must(events.ParseMessageID(id(n))) }
	received := func(n, from, text string) events.MessageReceived {
		return events.MessageReceived{SessionID: session, MessageID: msg(n), From: storetest.Must(events.ParseSender(from)), Text: storetest.Must(events.ParseMessageText(text)), Images: events.NoImages()}
	}
	started := func(turn events.TurnID, ids ...string) events.TurnStarted {
		var list []events.MessageID
		for _, n := range ids {
			list = append(list, msg(n))
		}
		return events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: storetest.Must(events.NewMessageIDList(list))}
	}
	text := func(turn events.TurnID, n, piece string) events.AssistantTextAppended {
		return events.AssistantTextAppended{SessionID: session, TurnID: turn, MessageID: msg(n), Text: storetest.Must(events.ParseTextPiece(piece))}
	}
	call := storetest.Must(events.ParseToolCallID(id("000000000031")))
	storetest.Given(t, store,
		storetest.SessionCreated(sessionID),
		withImage(received("000000000001", "user", "Run echo hi on [image 1]."), 1),
		started(turn1, "000000000001"),
		events.ToolCallRequested{SessionID: session, TurnID: turn1, ToolCallID: call, Command: storetest.Must(events.ParseCommand("echo hi")),
			Description: storetest.Must(events.ParseDescription("Say hi")),
			Env:         storetest.Must(events.NewEnv(map[string]string{"B": "1", "A": "2"})), Stdin: events.NewText("abc")},
		events.ToolCallCompleted{SessionID: session, TurnID: turn1, ToolCallID: call, ExitCode: storetest.Must(events.NewExitCode(0)),
			Stdout: events.NewText(strings.Repeat("x", 5000)), Stderr: events.NewText("")},
		text(turn1, "000000000021", "do"), text(turn1, "000000000021", "ne"),
		events.AssistantMessageCompleted{SessionID: session, TurnID: turn1, MessageID: msg("000000000021"),
			RuntimeMessageID: storetest.Must(events.ParseRuntimeMessageID("u")), Model: storetest.Must(events.ParseModelName("m")),
			Usage: events.NoUsage(), StopReason: storetest.Must(events.ParseStopReason("end_turn"))},
		storetest.TurnEnded(session, turn1),
		received("000000000002", "session:00000000-0000-7000-8000-000000000009", "child done"),
		started(turn2, "000000000002"),
		text(turn2, "000000000022", "PELI"),
		storetest.TurnEnded(session, turn2),
		received("000000000003", "user", "now"),
		started(current, "000000000003"),
	)

	got, err := Checkpoint(t.Context(), store, session, current)
	if err != nil {
		t.Fatal(err)
	}

	position := storetest.Saved(t, store)[4].Position
	want := "<conversation-checkpoint>\n" + checkpointIntro + "\n" +
		"[message from user] Run echo hi on [image 1]. (attached, not shown here: [image 1])\n" +
		"[bash] $ echo hi  (env: A, B; stdin: 3 bytes)\n" +
		"[exit 0] stdout: " + strings.Repeat("x", 4096) + "[truncated, see event " + itoa(position) + "] / stderr: \n" +
		"[assistant] done\n" +
		"[message from session:00000000-0000-7000-8000-000000000009] child done\n" +
		"[assistant, cut off] PELI\n" +
		"</conversation-checkpoint>"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func withImage(m events.MessageReceived, number int) events.MessageReceived {
	m.Images = storetest.Must(events.NewImageList([]events.Image{{
		Number:     storetest.Must(events.NewImageNumber(number)),
		ID:         events.ImageIDOf([]byte("png")),
		MediaType:  storetest.Must(events.ParseImageMediaType("image/png")),
		Size:       storetest.Must(events.NewImageSize(3)),
		Dimensions: events.UnknownImageDimensions(),
	}}))
	return m
}

func TestASessionWithNoEarlierTurnHasNoCheckpoint(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	got, err := Checkpoint(t.Context(), store, session, storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000013")))
	if err != nil || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
}

// checkpointed is a turn with one message, then calls with 5000 bytes of output each, a reply after every tenth, and a
// last reply.
func checkpointed(t *testing.T, n int, message string, calls int) []core.Event {
	t.Helper()
	id := func(kind, i int) string { return fmt.Sprintf("00000000-0000-7000-9000-%02d%02d%08d", kind, n, i) }
	turn := storetest.Must(events.ParseTurnID(id(1, 0)))
	received := storetest.Must(events.ParseMessageID(id(2, 0)))
	happened := []core.Event{
		events.MessageReceived{SessionID: session, MessageID: received, From: storetest.Must(events.ParseSender("user")), Text: storetest.Must(events.ParseMessageText(message)), Images: events.NoImages()},
		events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{received}))},
	}
	reply := func(i int, text string) {
		message := storetest.Must(events.ParseMessageID(id(4, i)))
		happened = append(happened,
			events.AssistantTextAppended{SessionID: session, TurnID: turn, MessageID: message, Text: storetest.Must(events.ParseTextPiece(text))},
			events.AssistantMessageCompleted{SessionID: session, TurnID: turn, MessageID: message, RuntimeMessageID: storetest.Must(events.ParseRuntimeMessageID("u")), Model: storetest.Must(events.ParseModelName("m")), Usage: events.NoUsage(), StopReason: storetest.Must(events.ParseStopReason("end_turn"))})
	}
	for i := range calls {
		call := storetest.Must(events.ParseToolCallID(id(3, i)))
		happened = append(happened,
			events.ToolCallRequested{SessionID: session, TurnID: turn, ToolCallID: call, Command: storetest.Must(events.ParseCommand(fmt.Sprintf("cat %d-%d", n, i))), Description: storetest.Must(events.ParseDescription("Read")), Env: storetest.Must(events.NewEnv(nil)), Stdin: events.NewText("")},
			events.ToolCallCompleted{SessionID: session, TurnID: turn, ToolCallID: call, ExitCode: storetest.Must(events.NewExitCode(0)), Stdout: events.NewText(strings.Repeat("x", 5000)), Stderr: events.NewText("")})
		if i%10 == 9 {
			reply(i, fmt.Sprintf("so far %d-%d", n, i))
		}
	}
	reply(calls, fmt.Sprintf("final %d", n))
	return append(happened, storetest.TurnEnded(session, turn))
}

func TestAnOverlongHistoryLeavesOutTheOldestCommandsAndKeepsEveryMessageAndLastReply(t *testing.T) {
	long := func(letter string, size int) string { return strings.Repeat(letter, size) }
	type turn struct {
		message string
		calls   int
	}
	for name, tc := range map[string]struct {
		turns     []turn
		want, not []string
	}{
		"several turns": {[]turn{{"REQUEST-1", 75}, {"REQUEST-2", 50}},
			[]string{"[message from user] REQUEST-1\n[left out from here on: ", "so far 1-9\n", "final 1\n", "REQUEST-2\n[bash] $ cat 2-0\n[exit 0]", "cat 2-49\n", "final 2\n"},
			[]string{"cat 1-0\n", "oldest turns"}},
		"one turn": {[]turn{{"REQUEST-1", 800}},
			[]string{"REQUEST-1\n[left out from here on: ", "so far 1-9\n", "cat 1-799\n[exit 0]", "final 1\n"},
			[]string{"cat 1-0\n", " replies]"}},
		"replies too": {[]turn{{long("a", 200<<10), 10}, {long("b", 200<<10-300), 10}},
			[]string{"commands with their output, 1 replies]\n[assistant] final 1\n", long("a", 200<<10), long("b", 200<<10-300), "final 2\n"},
			[]string{"cat 2-9\n", "so far 1-9"}},
		"long messages": {[]turn{{long("a", 150<<10), 1}, {long("b", 150<<10), 1}, {long("c", 150<<10), 1}},
			[]string{"[message from user] " + long("a", 4096) + "[truncated, see event ", "final 1\n", long("b", 150<<10), long("c", 150<<10), "final 3\n"},
			[]string{long("a", 4097), "oldest turns"}},
	} {
		t.Run(name, func(t *testing.T) {
			store := storetest.NewStore(t)
			storetest.Given(t, store, storetest.SessionCreated(sessionID))
			for i, turn := range tc.turns {
				storetest.Given(t, store, checkpointed(t, i+1, turn.message, turn.calls)...)
			}
			current := storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000999"))
			checkpoint, err := Checkpoint(t.Context(), store, session, current)
			if err != nil {
				t.Fatal(err)
			}
			briefing, err := replacedBriefing(t.Context(), store, session, current, 1)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(checkpoint, shortenedNote+logSearch) || !strings.HasPrefix(briefing, handedOverNote) || !strings.Contains(briefing, shortenedNote) {
				t.Error("it doesn't say that it was shortened and how to search the log")
			}
			for kind, got := range map[string]string{"checkpoint": checkpoint, "catch-up": briefing} {
				if len(got) > checkpointLimit+4096 {
					t.Errorf("%s: %d bytes", kind, len(got))
				}
				for _, want := range tc.want {
					if !strings.Contains(got, want) {
						t.Errorf("%s: no %.80q", kind, want)
					}
				}
				for _, not := range tc.not {
					if strings.Contains(got, not) {
						t.Errorf("%s: has %.80q", kind, not)
					}
				}
			}
		})
	}
}

func TestAHistoryOfTooManyLongMessagesLeavesOutTheOldestTurns(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	for i := range 99 {
		storetest.Given(t, store, checkpointed(t, i+1, strings.Repeat("a", 5000), 0)...)
	}

	got, err := Checkpoint(t.Context(), store, session, storetest.Must(events.ParseTurnID("00000000-0000-7000-9000-000000000999")))

	if err != nil || len(got) > checkpointLimit+4096 || !strings.Contains(got, " oldest turns]\n") || strings.Contains(got, "final 1\n") || !strings.Contains(got, "final 99\n") {
		t.Errorf("got %d bytes, %v", len(got), err)
	}
}

func TestABriefingIsTheNoteThenTheTurnsThatStartedAfterWhatTheReplacementCovers(t *testing.T) {
	store := storetest.NewStore(t)
	storetest.Given(t, store, storetest.SessionCreated(sessionID))
	turn := func(n int) events.TurnID {
		return storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-9000-%012d", 100+n)))
	}
	for i, text := range []string{"covered", "missed", "current"} {
		message := storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", 200+i)))
		storetest.Given(t, store,
			events.MessageReceived{SessionID: session, MessageID: message, From: storetest.Must(events.ParseSender("user")), Text: storetest.Must(events.ParseMessageText(text)), Images: events.NoImages()},
			events.TurnStarted{SessionID: session, TurnID: turn(i), MessageIDs: storetest.Must(events.NewMessageIDList([]events.MessageID{message}))},
			storetest.TurnEnded(session, turn(i)),
		)
	}
	saved := storetest.Saved(t, store)
	for name, tc := range map[string]struct {
		covers int
		want   string
	}{
		"one turn meanwhile": {3, handedOverNote + "\n\n<conversation-catch-up>\n" + handedOverCatchUp + "\n[message from user] missed\n</conversation-catch-up>"},
		"none meanwhile":     {6, handedOverNote},
	} {
		got, err := replacedBriefing(t.Context(), store, session, turn(2), saved[tc.covers].Position)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, tc.want)
		}
	}
}

func TestAForksCheckpointTellsWhatItInheritedAndNotWhatWaitedOrCameLater(t *testing.T) {
	store := storetest.NewStore(t)
	const forkID = "00000000-0000-7000-8000-000000000002"
	fork := storetest.Must(events.ParseSessionID(forkID))
	message := func(n int) events.MessageID {
		return storetest.Must(events.ParseMessageID(fmt.Sprintf("00000000-0000-7000-9000-%012d", n)))
	}
	turn := func(n int) events.TurnID {
		return storetest.Must(events.ParseTurnID(fmt.Sprintf("00000000-0000-7000-9000-%012d", 100+n)))
	}
	storetest.Given(t, store, storetest.SessionCreated(sessionID), storetest.MessageReceived(session, message(1), "inherited"))
	storetest.Given(t, store, storetest.Turn(session, turn(1), message(1))...)
	storetest.Given(t, store, storetest.MessageReceived(session, message(2), "waiting"))
	storetest.Given(t, store, storetest.SessionForked(forkID, session, int64(len(storetest.Saved(t, store)))))
	storetest.Given(t, store, storetest.Turn(session, turn(2), message(2))...)
	storetest.Given(t, store, storetest.MessageReceived(fork, message(3), "own"))
	storetest.Given(t, store, storetest.Turn(fork, turn(3), message(3))...)

	got, err := Checkpoint(t.Context(), store, fork, turn(4))

	want := "<conversation-checkpoint>\n" + checkpointIntro + "\n[message from user] inherited\n[message from user] own\n</conversation-checkpoint>"
	if err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
