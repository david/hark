package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

// paragraphs is a reply of n one-row paragraphs, 2n-1 rows, in the form an event's JSON holds.
func paragraphs(name string, n int) string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("%s %d", name, i+1))
	}
	return strings.Join(out, `\n\n`)
}

// reading is a session at work on a turn, after 20 messages, whose history is drawn. Its view is 15 rows high.
func reading(t *testing.T) (*model, *feeder) {
	t.Helper()
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 19})
	m.messages(1, 20)
	f := &feeder{m: m, e: events{position: 20}}
	f.turn("start")
	m.Update(streamMsg{caughtUp: true})
	if m.view.Height() != 15 || !m.view.AtBottom() {
		t.Fatalf("set up: the view is %d rows high, at its end: %v", m.view.Height(), m.view.AtBottom())
	}
	return m, f
}

func checkStopped(t *testing.T, m *model, when, first string) {
	t.Helper()
	if m.topLine() != first || m.atEnd || !strings.Contains(m.edgeLabel(t), "more line") {
		t.Errorf("%s: the top line is %q, want %q; following: %v, label %q", when, m.topLine(), first, m.atEnd, m.edgeLabel(t))
	}
}

func checkFollows(t *testing.T, m *model, when string) {
	t.Helper()
	if !m.atEnd || !m.view.AtBottom() || m.edgeLabel(t) != "" {
		t.Errorf("%s: the view doesn't follow the end: its top line is %q, label %q", when, m.topLine(), m.edgeLabel(t))
	}
}

func TestTheViewStopsAtTheFirstLineOfAReplyTallerThanIt(t *testing.T) {
	m, f := reading(t)
	f.text("a1", paragraphs("one", 6))
	checkFollows(t, m, "a reply that fits with the rows below it")
	f.text("a1", `\n\n`+paragraphs("more", 4))
	checkStopped(t, m, "taller", "one 1")
	offset := m.view.YOffset()
	f.text("a1", `\n\n`+paragraphs("rest", 10))
	f.call("c1", "Look", 0)
	f.text("a2", paragraphs("two", 20))
	f.end("completed")
	f.turn("next")
	checkStopped(t, m, "after more text, a call, another reply and a turn", "one 1")
	if m.view.YOffset() != offset {
		t.Errorf("the stopped view moved from %d to %d", offset, m.view.YOffset())
	}
}

func TestAStreamedReplyNeverMovesTheViewBackNorItsFirstLineOffTheScreen(t *testing.T) {
	m, f := reading(t)
	offset := m.view.YOffset()
	for i := range 40 {
		f.text("a1", fmt.Sprintf(`line %d of it\n\n`, i+1))
		if m.view.YOffset() < offset {
			t.Errorf("line %d moved the view back from %d to %d", i+1, offset, m.view.YOffset())
		}
		offset = m.view.YOffset()
		if !strings.Contains(ansi.Strip(m.view.View()), "line 1 of it") {
			t.Fatalf("line %d moved the first one off the screen", i+1)
		}
	}
	checkStopped(t, m, "in the end", "line 1 of it")
}

func TestAReplyThatFitsOnceFinishedLetsTheViewGoOn(t *testing.T) {
	m, f := reading(t)
	f.text("a1", paragraphs("one", 7))
	if m.topLine() != "one 1" || m.atEnd {
		t.Fatalf("set up: 13 rows and those below them don't hold the view of 15: top line %q", m.topLine())
	}
	offset := m.view.YOffset()
	for i := range 6 {
		f.call(fmt.Sprintf("c%d", i), "Look", 0)
		checkFollows(t, m, fmt.Sprintf("call %d", i))
		if m.view.YOffset() < offset {
			t.Errorf("call %d moved the view back from %d to %d", i, offset, m.view.YOffset())
		}
		offset = m.view.YOffset()
	}
	f.text("a2", paragraphs("two", 7))
	f.end("completed")
	checkFollows(t, m, "the turn's end")
}

func TestAHeldViewThatTheUserMovedStaysWhereItIsWhenTheReplyEnds(t *testing.T) {
	m, f := reading(t)
	f.text("a1", paragraphs("one", 7))
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	offset := m.view.YOffset()
	f.end("completed")
	if m.atEnd || m.view.YOffset() != offset {
		t.Errorf("following: %v, the view moved from %d to %d", m.atEnd, offset, m.view.YOffset())
	}

	m, f = reading(t)
	f.text("a1", paragraphs("one", 7))
	m.press("end")
	checkFollows(t, m, "End while held")
	f.text("a1", `\n\n`+paragraphs("more", 9))
	checkFollows(t, m, "more of the reply")

	m, f = reading(t)
	f.text("a1", paragraphs("one", 7))
	x, y := find(t, m, "one 3")
	drag(t, m, x, y, x+4, y)
	f.end("completed")
	checkHeld(t, m, "the reply ended", "one 3", y)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	checkFollows(t, m, "the selection cleared")
}

func TestAMessageSentWhileAReplyIsWrittenShowsAndStaysOnScreen(t *testing.T) {
	m, f := reading(t)
	f.text("a1", paragraphs("one", 6))
	checkFollows(t, m, "set up")
	shows := func(when string) {
		t.Helper()
		checkFollows(t, m, when)
		if !strings.Contains(ansi.Strip(m.view.View()), "my question") {
			t.Errorf("%s: the message isn't on the screen:\n%s", when, ansi.Strip(m.view.View()))
		}
	}
	m.enter("my question")
	shows("sent")
	f.text("a1", `\n\nmore`)
	shows("the reply grew")
	f.add("message-received.v1", `{"messageId":"mine","from":"user","text":"my question"}`)
	m.Update(sentMsg{send: m.pending[0], messageID: "mine"})
	for i := range 10 {
		f.text("a1", `\n\nmore`)
		shows(fmt.Sprintf("recorded, and %d more lines", i+1))
	}
	f.call("c1", "Look", 0)
	f.text("a2", paragraphs("two", 12))
	checkStopped(t, m, "a later long reply", "two 1")
}

func TestAReplyThatFitsAgainWhileWrittenStopsTheViewAgain(t *testing.T) {
	m, f := reading(t)
	f.text("a1", paragraphs("one", 7))
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	checkFollows(t, m, "all of it in view")
	f.text("a1", `\n\n`+paragraphs("more", 20))
	checkStopped(t, m, "taller again", "one 1")
}

func TestAReplyAboveLongQueuedMessagesDoesntMoveTheViewBack(t *testing.T) {
	m, f := reading(t)
	for i := range 8 {
		f.add("message-received.v1", fmt.Sprintf(`{"messageId":"q%d","from":"user","text":"queued %d"}`, i, i))
	}
	top := m.topLine()
	f.text("a1", paragraphs("one", 12))
	checkFollows(t, m, "a long reply above the queue")
	if m.topLine() != top {
		t.Errorf("the top line went from %q to %q", top, m.topLine())
	}
}

func TestALongReplyAfterManyCallsThatFoldStopsTheView(t *testing.T) {
	m, f := reading(t)
	for i := range 40 {
		f.call(fmt.Sprintf("c%d", i), "Look", 0)
	}
	f.text("a1", paragraphs("one", 30))
	checkStopped(t, m, "in one piece", "one 1")
}

func TestAReplyInOnePieceDoesntOvershootItsFirstLine(t *testing.T) {
	m, f := reading(t)
	f.text("a1", paragraphs("one", 40))
	checkStopped(t, m, "in one event", "one 1")

	m, f = reading(t)
	f.e.add("assistant-text-appended.v1", `{"messageId":"a1","text":"a remark"}`)
	f.e.add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Look"}`)
	f.e.add("assistant-text-appended.v1", `{"messageId":"a2","text":"`+paragraphs("two", 40)+`"}`)
	f.e.add("assistant-text-appended.v1", `{"messageId":"a3","text":"`+paragraphs("three", 40)+`"}`)
	f.e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	m.events(f.e.list[len(f.e.list)-5:]...)
	checkStopped(t, m, "with the rest of its turn in one update", "two 1")
	m.press("end")
	checkFollows(t, m, "End, past the second long reply too")
}

func TestShortRepliesNeverStopTheViewHoweverLongTheTurn(t *testing.T) {
	m, f := reading(t)
	for i := range 20 {
		f.text(fmt.Sprintf("a%d", i), paragraphs("remark", 3))
		f.call(fmt.Sprintf("c%d", i), "Look", 0)
		checkFollows(t, m, fmt.Sprintf("remark %d", i))
	}
	f.end("completed")
	checkFollows(t, m, "the turn's end")
}

func TestBackAtTheEndTheSameReplyDoesntStopTheViewAgainButALaterOneDoes(t *testing.T) {
	for name, back := range map[string]func(*model){
		"End": func(m *model) { m.press("end") },
		"the wheel": func(m *model) {
			for range 10 {
				m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
			}
		},
		"PgDn":      func(m *model) { m.press("pgdown", "pgdown", "pgdown") },
		"a message": func(m *model) { m.enter("go on") },
	} {
		m, f := reading(t)
		f.text("a1", paragraphs("one", 12))
		checkStopped(t, m, name+": set up", "one 1")
		back(m)
		checkFollows(t, m, name)
		for range 20 {
			f.text("a1", `\n\nmore`)
			checkFollows(t, m, name+", the same reply")
		}
		m.Update(tea.WindowSizeMsg{Width: 60, Height: 60})
		m.Update(tea.WindowSizeMsg{Width: 60, Height: 19})
		f.text("a1", " words")
		checkFollows(t, m, name+", the same reply, once it fitted a taller window")
		f.call("c1", "Look", 0)
		f.text("a2", paragraphs("two", 12))
		checkStopped(t, m, name+", a later reply", "two 1")
	}
}

func TestALongReplyDoesntMoveAViewScrolledUpNorHoldItWhenItGoesBack(t *testing.T) {
	m, f := reading(t)
	m.press("pgup")
	offset := m.view.YOffset()
	f.text("a1", paragraphs("one", 12))
	if m.view.YOffset() != offset {
		t.Errorf("the reply moved the view from %d to %d", offset, m.view.YOffset())
	}
	m.press("end")
	checkFollows(t, m, "End")
	f.text("a1", `\n\nmore`)
	checkFollows(t, m, "more of the reply")
}

func TestALongReplyDoesntMoveASelectionWhoseEndGoesBackToTheEnd(t *testing.T) {
	m, f := reading(t)
	f.text("a1", "chosen words")
	x, y := find(t, m, "chosen")
	drag(t, m, x, y, x+5, y)
	f.text("a1", `\n\n`+paragraphs("one", 12))
	checkHeld(t, m, "the reply grew", "chosen", y)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	checkFollows(t, m, "Esc")
	f.text("a1", `\n\nmore`)
	checkFollows(t, m, "more of the reply")
}

func TestASessionOpensAtItsEndHoweverLongItsLastReply(t *testing.T) {
	long := paragraphs("one", 12)
	for name, sized := range map[string]bool{"sized first": true, "sized last": false} {
		m := newModel(t.Context(), &fakeAPI{}, "hark-tui", api.Session{SessionID: "s1"})
		size := tea.WindowSizeMsg{Width: 60, Height: 19}
		if sized {
			m.Update(size)
		}
		f := &feeder{m: m}
		m.Update(streamMsg{state: client.Live})
		f.turn("start")
		f.text("a0", long)
		f.e.add("assistant-text-appended.v1", `{"messageId":"a1","text":"`+long+`"}`)
		m.Update(streamMsg{events: f.e.list[len(f.e.list)-1:], caughtUp: true})
		m.Update(size)
		checkFollows(t, m, name)
		f.text("a1", `\n\nmore`)
		checkFollows(t, m, name+", more of a reply that was long already")
		f.call("c1", "Look", 0)
		f.text("a2", long)
		checkStopped(t, m, name+", a new reply", "one 1")
	}
}

func TestAReplyStillShortWhenItsSessionOpensStopsTheViewOnceItIsLong(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 19})
	f := &feeder{m: m}
	f.turn("start")
	f.text("a1", paragraphs("one", 3))
	m.Update(streamMsg{caughtUp: true})
	f.text("a1", `\n\n`+paragraphs("two", 12))
	checkStopped(t, m, "opened in the middle of the reply", "one 1")
}

func TestAResizeStopsTheViewOnlyForAReplyStillBeingWritten(t *testing.T) {
	small := tea.WindowSizeMsg{Width: 60, Height: 14}
	m, f := reading(t)
	f.text("a1", paragraphs("one", 7))
	f.end("completed")
	m.Update(small)
	checkFollows(t, m, "a finished reply")

	m, f = reading(t)
	f.text("a1", paragraphs("one", 7))
	m.Update(small)
	checkStopped(t, m, "a reply being written", "one 1")
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 12})
	checkStopped(t, m, "resized while stopped", "one 1")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	checkFollows(t, m, "all of it in view")
}

func TestTheFeedEndsABatchWhereTheHistoryDoes(t *testing.T) {
	f := newFeed(t.Context())
	event := func(position int64) streamMsg {
		return streamMsg{events: []client.Event{{Event: api.Event{Position: position}}}}
	}
	for _, msg := range []streamMsg{{state: client.Live}, event(1), event(2), {caughtUp: true}, event(3)} {
		f.stream <- msg
	}
	history, rest := f.next().(streamMsg), f.next().(streamMsg)
	if history.state != client.Live || !history.caughtUp || len(history.events) != 2 || rest.caughtUp || len(rest.events) != 1 {
		t.Errorf("got %+v, then %+v", history, rest)
	}
}

func TestTheFirstLongReplyOfANewSessionStopsTheViewButNotOnceReopened(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	script := s.script("reply " + strings.Repeat("many words ", 400) + "\n")
	view := func(a *attached) (top string, following bool) {
		a.quit("ctrl+c")
		return a.model.topLine(), a.model.atEnd
	}
	a := attach(t, s.env(), "--runtime", "scripted", "--script", script, "--cwd", s.dir)
	a.waitFor(t, "status: new session")
	a.typeLine("hello")
	a.waitFor(t, "many words", "↓ 20")
	id := a.id()
	if top, following := view(a); following || !strings.HasPrefix(top, "many words") {
		t.Errorf("new: following %v, the top line is %q", following, top)
	}
	b := attach(t, s.env(), id)
	b.waitFor(t, "many words", "↓ 20")
	if _, following := view(b); !following {
		t.Error("reopened: the view isn't at the end")
	}
	if rows := strings.Split(ansi.Strip(b.model.view.View()), "\n"); !slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, "↓ 20") }) {
		t.Errorf("reopened: the turn's end isn't in view:\n%s", strings.Join(rows, "\n"))
	}
}
