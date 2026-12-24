package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
)

type fakeAPI struct {
	created     []client.NewSession
	newID       string
	createErr   error
	titles      map[string]string
	sent        []string
	images      [][]client.Image
	id          string
	err         error
	interrupts  int
	interrupted bool
	stored      map[string][]byte
	fetches     []string
	listed      []client.Listed
	lifecycle   func(since int64, onEvent func(client.Event) error)
}

func (f *fakeAPI) NewSession(_ context.Context, s client.NewSession) (string, error) {
	f.created = append(f.created, s)
	return f.newID, f.createErr
}

func (f *fakeAPI) Sessions(context.Context) ([]client.Listed, error) {
	return f.listed, nil
}

func (f *fakeAPI) Image(_ context.Context, id string) ([]byte, error) {
	f.fetches = append(f.fetches, id)
	data, ok := f.stored[id]
	if !ok {
		return nil, errors.New("image " + id + " does not exist")
	}
	return data, nil
}

func (f *fakeAPI) Interrupt(context.Context, string) (bool, error) {
	f.interrupts++
	return f.interrupted, f.err
}

func (f *fakeAPI) Session(_ context.Context, id string) (client.Session, error) {
	title, ok := f.titles[id]
	if !ok {
		return client.Session{}, errors.New("session " + id + " not found")
	}
	return client.Session{SessionID: id, Title: title}, nil
}

func (f *fakeAPI) Send(_ context.Context, _, text string, images ...client.Image) (string, error) {
	f.sent = append(f.sent, text)
	f.images = append(f.images, images)
	return f.id, f.err
}

func (f *fakeAPI) Follow(ctx context.Context, path string, since int64, onEvent func(client.Event) error, _ func(client.State, error)) error {
	if path == lifecyclePath && f.lifecycle != nil {
		f.lifecycle(since, onEvent)
	}
	<-ctx.Done()
	return ctx.Err()
}

func testModel(t *testing.T, a api) *model {
	m := newModel(t.Context(), a, "hark-tui", client.Session{SessionID: "s1", Model: "opus"})
	m.styles.clock.zone = time.UTC
	m.observe = func(string) {}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

func (m *model) enter(text string) tea.Cmd {
	m.input.SetValue(text)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func (m *model) events(e ...client.Event) {
	m.Update(streamMsg{events: e})
}

// result runs a command and returns its message, leaving out the spinner's ticks, which a send now starts alongside it,
// and running the commands of a batch within the batch.
func result(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return msg
	}
	msgs := make(chan tea.Msg, 16)
	start := func(batch tea.BatchMsg) {
		for _, c := range batch {
			go func() {
				if c != nil {
					msgs <- c()
				}
			}()
		}
	}
	start(batch)
	timeout := time.After(5 * time.Second)
	for {
		select {
		case msg := <-msgs:
			if inner, ok := msg.(tea.BatchMsg); ok {
				start(inner)
				continue
			}
			if _, tick := msg.(spinner.TickMsg); msg != nil && !tick {
				return msg
			}
		case <-timeout:
			panic("no message but the spinner's ticks")
		}
	}
}

func received(position int64, id, text string) client.Event {
	return client.Event{Position: position, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"` + id + `","from":"user","text":"` + text + `"}`)}
}

func TestASentMessageShowsAsSendingUntilTheServerRecordsIt(t *testing.T) {
	m := testModel(t, &fakeAPI{id: "m1"})
	cmd := m.enter("hello")
	if !strings.Contains(m.snapshot, "you: hello (sending…)") || m.input.Value() != "" {
		t.Fatalf("after Enter:\n%s\ninput %q", m.snapshot, m.input.Value())
	}
	m.Update(result(cmd))
	if !strings.Contains(m.snapshot, "you: hello (sending…)") {
		t.Errorf("before the server recorded it:\n%s", m.snapshot)
	}
	m.events(received(1, "m1", "hello"))
	if got := m.snapshot; strings.Count(got, "hello") != 1 || strings.Contains(got, "sending") {
		t.Errorf("after the server recorded it:\n%s", got)
	}
}

func TestAMessageRecordedBeforeItsSendReturnsShowsOnce(t *testing.T) {
	m := testModel(t, &fakeAPI{id: "m1"})
	cmd := m.enter("hello")
	m.events(received(1, "m1", "hello"))
	m.Update(result(cmd))
	if got := m.snapshot; strings.Count(got, "hello") != 1 || strings.Contains(got, "sending") {
		t.Errorf("got:\n%s", got)
	}
}

func TestAFailedSendShowsAsNotSent(t *testing.T) {
	m := testModel(t, &fakeAPI{err: errors.New("session s1 is killed")})
	m.Update(result(m.enter("hello")))
	if !strings.Contains(m.snapshot, "you: hello (not sent: session s1 is killed)") {
		t.Errorf("got:\n%s", m.snapshot)
	}
}

type silentAPI struct{ fakeAPI }

func (silentAPI) Send(ctx context.Context, _, _ string, _ ...client.Image) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestASendWithoutAnAnswerFailsAndClearsIfTheServerRecordedIt(t *testing.T) {
	m := testModel(t, &silentAPI{})
	m.timeout = time.Millisecond
	m.Update(result(m.enter("hello")))
	m.Update(result(m.enter("hello")))
	if strings.Count(m.snapshot, "you: hello (not sent: no answer from the server)") != 2 {
		t.Fatalf("got:\n%s", m.snapshot)
	}
	other := received(1, "m0", "hello")
	other.Metadata = jsontext.Value(`{"actor":"user","client":"another"}`)
	m.events(other)
	if strings.Count(m.snapshot, "(not sent") != 2 {
		t.Errorf("another client's message cleared a failed one:\n%s", m.snapshot)
	}
	mine := received(2, "m1", "hello")
	mine.Metadata = jsontext.Value(`{"actor":"user","client":"hark-tui"}`)
	m.events(mine)
	if strings.Count(m.snapshot, "(not sent") != 1 || strings.Count(m.snapshot, "you: hello\n") != 2 {
		t.Errorf("the recorded message is still shown as not sent, or shown twice:\n%s", m.snapshot)
	}
}

func TestAMessageRecordedBeforeItsSendFailsShowsOnceAndNotAsNotSent(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.enter("hello")
	m.enter("hello")
	first := m.pending[0]
	mine := received(1, "m1", "hello")
	mine.Metadata = jsontext.Value(`{"actor":"user","client":"hark-tui"}`)
	m.events(mine)
	if len(m.pending) != 1 || m.pending[0] == first {
		t.Fatalf("the event didn't settle the oldest of the two sends")
	}
	m.Update(sentMsg{send: first, err: errors.New("no answer from the server")})
	if got := m.snapshot; strings.Contains(got, "not sent") || strings.Count(got, "you: hello\n") != 1 || strings.Count(got, "you: hello (sending…)\n") != 1 {
		t.Errorf("got:\n%s", got)
	}
}

func TestABlankMessageIsNotSent(t *testing.T) {
	f := &fakeAPI{}
	m := testModel(t, f)
	if cmd := m.enter(" \n "); cmd != nil || len(m.pending) != 0 {
		t.Errorf("a blank message was sent")
	}
}

func TestCtrlCAndCtrlDQuitAndStopFollowing(t *testing.T) {
	for _, k := range []tea.KeyPressMsg{{Code: 'c', Mod: tea.ModCtrl}, {Code: 'd', Mod: tea.ModCtrl}} {
		m := testModel(t, &fakeAPI{})
		_, cmd := m.Update(k)
		if cmd == nil {
			t.Fatalf("%s: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok || m.ctx.Err() == nil {
			t.Errorf("%s didn't quit and stop following", k)
		}
	}
}

func TestTheStatusLineShowsTheSessionsStateButNotItsID(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	if status := m.statusText(); strings.Contains(status, "s1") {
		t.Errorf("the session ID is in the status: %q", status)
	}
	if want := "status: connecting…   opus · context 100%"; !strings.Contains(m.snapshot, want) {
		t.Errorf("got:\n%s\nwant %q", m.snapshot, want)
	}
	m.Update(streamMsg{state: client.Live})
	m.events(client.Event{Position: 1, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":[]}`)})
	if want := "status: opus · context 100%"; !strings.Contains(m.snapshot, want) {
		t.Errorf("got:\n%s\nwant %q", m.snapshot, want)
	}
	m.Update(streamMsg{state: client.Reconnecting, err: errors.New("the stream ended")})
	if want := "alert: reconnecting: the stream ended\nstatus: offline   opus · context 100%"; !strings.Contains(m.snapshot, want) {
		t.Errorf("got:\n%s\nwant %q", m.snapshot, want)
	}
	m.Update(streamMsg{state: client.Live})
	if want := "Working…\nstatus: opus · context 100%"; !strings.HasSuffix(m.snapshot, want) || strings.Contains(m.snapshot, "alert:") {
		t.Errorf("after reconnecting, got:\n%s\nwant it to end with %q and no alert", m.snapshot, want)
	}
	m.Update(streamMsg{state: client.Reconnecting, err: errors.New("the stream ended")})
	m.Update(streamMsg{ended: true, err: errors.New("boom")})
	if want := "alert: disconnected: boom\nstatus: disconnected   opus · context 100%"; !strings.Contains(m.snapshot, want) {
		t.Errorf("got:\n%s\nwant %q", m.snapshot, want)
	}
}

func TestEscInterruptsARunningTurnOnly(t *testing.T) {
	f := &fakeAPI{interrupted: true}
	m := testModel(t, f)
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	if m.Update(esc); f.interrupts != 0 || !strings.Contains(m.snapshot, "· nothing to interrupt: the session is idle") {
		t.Errorf("Esc on an idle session:\n%s", m.snapshot)
	}
	m.events(client.Event{Position: 1, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":[]}`)})
	_, cmd := m.Update(esc)
	if !strings.Contains(m.snapshot, "· interrupting…") {
		t.Errorf("while interrupting:\n%s", m.snapshot)
	}
	m.Update(result(cmd))
	if f.interrupts != 1 || strings.Contains(m.snapshot, "interrupting") {
		t.Errorf("after interrupting (%d calls):\n%s", f.interrupts, m.snapshot)
	}
	f.interrupted = false
	m.Update(interruptedMsg{})
	if !strings.Contains(m.snapshot, "· nothing to interrupt") {
		t.Errorf("when the turn had already ended:\n%s", m.snapshot)
	}
	m.Update(interruptedMsg{err: errors.New("boom")})
	if !strings.Contains(m.snapshot, "· interrupt failed: boom") {
		t.Errorf("when the interrupt failed:\n%s", m.snapshot)
	}
}

func (silentAPI) Interrupt(ctx context.Context, _ string) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

func TestAnInterruptWithoutAnAnswerFails(t *testing.T) {
	m := testModel(t, &silentAPI{})
	m.timeout = time.Millisecond
	m.events(client.Event{Position: 1, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":[]}`)})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(result(cmd))
	if !strings.Contains(m.snapshot, "· interrupt failed: no answer from the server") {
		t.Errorf("got:\n%s", m.snapshot)
	}
}

func (m *model) messages(from, to int) {
	for i := from; i <= to; i++ {
		m.events(received(int64(i), fmt.Sprintf("m%d", i), fmt.Sprintf("message %d", i)))
	}
}

func (m *model) press(keys ...string) {
	codes := map[string]tea.KeyPressMsg{
		"pgup":     {Code: tea.KeyPgUp},
		"pgdown":   {Code: tea.KeyPgDown},
		"end":      {Code: tea.KeyEnd},
		"ctrl+end": {Code: tea.KeyEnd, Mod: tea.ModCtrl},
	}
	for _, k := range keys {
		m.Update(codes[k])
	}
}

func TestScrolledUpTheViewStaysPutUntilItIsBackAtTheEnd(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m.messages(1, 20)
	if !m.view.AtBottom() || strings.Contains(m.snapshot, "new messages") {
		t.Fatalf("not following the end at first")
	}
	m.press("pgup")
	offset := m.view.YOffset()
	m.messages(21, 22)
	if m.view.YOffset() != offset || !strings.Contains(m.snapshot, "· ↓ new messages (End)") {
		t.Errorf("new content moved the view (%d, was %d) or isn't announced:\n%s", m.view.YOffset(), offset, m.snapshot)
	}
	top := m.topLine()
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 12})
	if m.topLine() != top || m.view.AtBottom() {
		t.Errorf("a resize moved the view: its top is %q, was %q", m.topLine(), top)
	}
	m.press("pgdown", "pgdown", "pgdown", "pgdown", "pgdown")
	if !m.view.AtBottom() || strings.Contains(m.snapshot, "new messages") {
		t.Fatalf("PgDn to the end doesn't follow again:\n%s", m.snapshot)
	}
	m.messages(23, 23)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 13})
	if !m.view.AtBottom() || !strings.HasSuffix(trimRows(m.view.View()), "you: message 23\n\n ⠋ Working…\n") {
		t.Errorf("at the end, new content or a resize lost the end:\n%q", trimRows(m.view.View()))
	}
}

func trimRows(view string) string {
	rows := strings.Split(ansi.Strip(view), "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return flat(strings.Join(rows, "\n"))
}

func (m *model) topLine() string {
	for row := range strings.SplitSeq(ansi.Strip(m.view.View()), "\n") {
		if !strings.HasPrefix(row, "▅") && !strings.HasPrefix(row, "▀") {
			return strings.TrimSpace(inside(row))
		}
	}
	return ""
}

func (m *model) long(from, to int) {
	for i := from; i <= to; i++ {
		m.events(received(int64(i), fmt.Sprintf("m%d", i), fmt.Sprintf("message %d %s", i, strings.Repeat("word ", 12))))
	}
}

func TestAResizeKeepsTheSameTextAtTheTop(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.long(1, 20)
	m.press("pgup")
	m.view.SetYOffset(m.starts[10] + 2)
	if top := m.topLine(); !strings.HasPrefix(top, "word") {
		t.Fatalf("set up: the top line is %q, not message 11's second", top)
	}
	m.Update(tea.WindowSizeMsg{Width: 25, Height: 12})
	if m.view.YOffset() != m.starts[10]+2 || m.view.AtBottom() {
		t.Errorf("narrower, the view's top moved off message 11's second line: offset %d, message 11 at %d", m.view.YOffset(), m.starts[10])
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	if m.view.YOffset() != m.starts[10]+2 {
		t.Errorf("wider, message 11 has one text row, so the view's top is its empty row, not %d but %d", m.starts[10]+2, m.view.YOffset())
	}
}

func TestWideningToTheEndFollowsItAgain(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 11})
	m.long(1, 6)
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m.long(7, 7)
	if !strings.Contains(m.snapshot, "new messages") {
		t.Fatal("set up: not scrolled up with new messages")
	}
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 20})
	if m.view.TotalLineCount() <= m.view.Height() {
		t.Fatal("set up: the conversation fits the window, so it would end at the bottom anyway")
	}
	if !m.view.AtBottom() || strings.Contains(m.snapshot, "new messages") {
		t.Fatalf("widened to the end, it isn't following:\n%s", m.snapshot)
	}
	m.long(8, 9)
	if !m.view.AtBottom() {
		t.Error("new messages after widening to the end don't follow")
	}
}

func TestEndAndTheWheelMoveTheView(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m.messages(1, 20)
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.view.AtBottom() {
		t.Fatal("the wheel didn't scroll up")
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m.messages(21, 21)
	if !m.view.AtBottom() {
		t.Error("wheeling back to the end doesn't follow again")
	}
	m.press("pgup")
	m.input.SetValue("draft")
	m.press("end")
	if m.view.AtBottom() {
		t.Error("End with a draft moved the view; it belongs to the input")
	}
	m.press("ctrl+end")
	if !m.view.AtBottom() {
		t.Error("Ctrl-End didn't go to the end")
	}
	m.press("pgup")
	m.input.SetValue("")
	m.press("end")
	if !m.view.AtBottom() {
		t.Error("End with an empty input didn't go to the end")
	}
}

func TestTheStatusLineShowsNoKeysAndShortensTheRest(t *testing.T) {
	m := newModel(t.Context(), &fakeAPI{}, "hark-tui", client.Session{SessionID: "00000000-0000-7000-8000-000000000001", Model: "opus"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m.Update(streamMsg{state: client.Reconnecting, err: errors.New("no hark server at /a/rather/long/path/to/the/hark.sock (start one with: hark server run)")})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	for _, test := range []struct {
		width int
		want  []string
	}{
		{100, []string{"opus", "offline", "nothing to interrupt"}},
		{60, []string{"offline", "nothing to"}},
		{25, []string{"offline"}},
		{12, []string{"offline"}},
	} {
		line := m.statusLine(test.width)
		if w := ansi.StringWidth(line); w > test.width {
			t.Errorf("at %d columns the line is %d wide: %q", test.width, w, line)
		}
		for _, want := range test.want {
			if !strings.Contains(line, want) {
				t.Errorf("at %d columns, no %q in %q", test.width, want, line)
			}
		}
		if hasKeys(line) || strings.Contains(line, "00000000") {
			t.Errorf("at %d columns, keys or the session ID in %q", test.width, line)
		}
	}
	if status := m.statusText(); hasKeys(status) {
		t.Errorf("keys in the plain view's status: %q", status)
	}
	m.Update(streamMsg{state: client.Live})
	if line := ansi.Strip(m.statusLine(60)); !strings.HasPrefix(line, "nothing to interrupt") {
		t.Errorf("at 60 columns the notice is gone: %q", line)
	}
	m.press("pgup")
	m.messages(1, 30)
	m.press("pgup")
	m.messages(31, 31)
	if line := m.statusLine(40); !strings.Contains(line, "↓ new messages") {
		t.Errorf("at 40 columns the new-messages marker is gone: %q", line)
	}
	m.Update(streamMsg{state: client.Reconnecting, err: errors.New("no hark server at /a/rather/long/path/to/the/hark.sock (start one with: hark server run)")})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "reconnecting: no hark server at /a/rather/long/path") {
		t.Errorf("the reason isn't on its own line:\n%s", view)
	}
}

func TestANoticeGoesAwayAfterAWhile(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	first := m.noticeID
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(noticeExpired(first))
	if !strings.Contains(m.snapshot, "nothing to interrupt") {
		t.Errorf("an earlier notice's expiry cleared a later one:\n%s", m.snapshot)
	}
	m.noticeFor = time.Millisecond
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(result(cmd))
	if strings.Contains(m.snapshot, "nothing to interrupt") {
		t.Errorf("the notice is still there:\n%s", m.snapshot)
	}
}

func TestAFailedMessageStaysWhereItWasSentAndCtrlRRetriesIt(t *testing.T) {
	f := &fakeAPI{err: errors.New("boom")}
	m := testModel(t, f)
	m.events(received(1, "m0", "first"))
	m.Update(result(m.enter("again")))
	m.events(received(2, "m9", "from elsewhere"))
	if want := "you: first\nyou: again (not sent: boom)\nyou: from elsewhere\nWorking…\nstatus: "; !strings.Contains(m.snapshot, want) || hasKeys(m.statusText()) {
		t.Fatalf("got:\n%s\nwant %q and no keys in the status", m.snapshot, want)
	}
	f.err, f.id = nil, "m10"
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if len(f.sent) != 1 || !strings.Contains(m.snapshot, "· can't retry until the connection is back") {
		t.Fatalf("Ctrl-R before the stream is live sent %q:\n%s", f.sent, m.snapshot)
	}
	m.Update(streamMsg{state: client.Live})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	_, cmd = m.Update(result(cmd))
	m.Update(result(cmd))
	if want := "you: first\nyou: from elsewhere\nyou: again (sending…)\nWorking…\nstatus: "; !strings.Contains(m.snapshot, want) || strings.Contains(m.snapshot, "Ctrl-R") {
		t.Errorf("after Ctrl-R, got:\n%s\nwant %q", m.snapshot, want)
	}
	m.events(received(3, "m10", "again"))
	if got := m.snapshot; strings.Count(got, "again") != 1 || strings.Contains(got, "sending") {
		t.Errorf("after the server recorded it:\n%s", got)
	}
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if !strings.Contains(m.snapshot, "status: nothing to retry") || len(f.sent) != 2 {
		t.Errorf("Ctrl-R with nothing failed:\n%s\nsent %q", m.snapshot, f.sent)
	}
}

func (f *fakeAPI) Head(_ context.Context, _ string, since int64) (int64, error) {
	return since, nil
}

type behindAPI struct{ fakeAPI }

func (behindAPI) Head(context.Context, string, int64) (int64, error) {
	return 99, nil
}

func TestCtrlRWaitsUntilTheStreamHasCaughtUp(t *testing.T) {
	f := &behindAPI{fakeAPI{err: errors.New("boom")}}
	m := testModel(t, f)
	m.Update(streamMsg{state: client.Live})
	m.Update(result(m.enter("again")))
	f.err = nil
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	m.Update(result(cmd))
	if len(f.sent) != 1 || !strings.Contains(m.snapshot, "status: still catching up; Ctrl-R again in a moment") {
		t.Errorf("Ctrl-R before the stream caught up sent %q:\n%s", f.sent, m.snapshot)
	}
}

func TestEnterGoesBackToTheEnd(t *testing.T) {
	m := testModel(t, &fakeAPI{id: "m99"})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m.messages(1, 20)
	m.press("pgup")
	m.enter("")
	if m.view.AtBottom() {
		t.Fatal("Enter on an empty input moved the view")
	}
	m.enter("hello")
	m.messages(21, 21)
	if !m.view.AtBottom() || strings.Contains(m.snapshot, "new messages") {
		t.Errorf("sending while scrolled up didn't go back to the end and follow it")
	}
}

func TestAnArchivedSessionKeepsTheTextAndSendsNothingUntilUnarchived(t *testing.T) {
	api := &fakeAPI{id: "m1"}
	m := testModel(t, api)
	m.events(client.Event{Position: 1, Type: "session-archived.v1", Data: jsontext.Value(`{"sessionId":"s1"}`), Metadata: jsontext.Value(`{"actor":"user"}`)})
	if !strings.Contains(m.snapshot, "· session archived by user") || !strings.Contains(m.snapshot, "status: archived") || hasKeys(m.statusText()) || strings.Contains(m.statusText(), "unarchive") {
		t.Fatalf("after the archive:\n%s", m.snapshot)
	}
	m.enter("hello")
	if len(api.sent) != 0 || m.input.Value() != "hello" || !strings.Contains(m.snapshot, "not sent: the session is archived") {
		t.Fatalf("after Enter: sent %q, input %q\n%s", api.sent, m.input.Value(), m.snapshot)
	}
	m.events(client.Event{Position: 2, Type: "session-unarchived.v1", Data: jsontext.Value(`{"sessionId":"s1"}`), Metadata: jsontext.Value(`{"actor":"user"}`)})
	m.Update(result(m.enter("hello")))
	if len(api.sent) != 1 {
		t.Errorf("after unarchiving: sent %q\n%s", api.sent, m.snapshot)
	}
}

func hasKeys(status string) bool {
	for _, key := range []string{"Enter", "⏎", "Esc", "Ctrl", "^C", "^R", "quit", "send"} {
		if strings.Contains(status, key) {
			return true
		}
	}
	return false
}

func TestAMessageTypedInAForkIsntTakenForAnInheritedOneWithTheSameText(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.enter("continue")
	failed := sentMsg{send: m.pending[0], err: errors.New("boom")}
	from := func(position int64, session, id string) client.Event {
		return client.Event{Position: position, Type: "message-received.v1", Data: jsontext.Value(`{"sessionId":"` + session + `","messageId":"` + id + `","from":"user","text":"continue"}`), Metadata: jsontext.Value(`{"actor":"user","client":"hark-tui"}`)}
	}
	m.events(from(1, "original", "m1"))
	if len(m.pending) != 1 {
		t.Fatal("the original's message settled the fork's")
	}
	m.Update(failed)
	if !strings.Contains(m.snapshot, "you: continue (not sent: boom)") {
		t.Errorf("the message is lost:\n%s", m.snapshot)
	}
	m.events(from(2, "s1", "m2"))
	if len(m.pending) != 0 {
		t.Error("its own event didn't settle it")
	}
}
