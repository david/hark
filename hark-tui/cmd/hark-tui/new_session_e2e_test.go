package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func (s *testServer) sessionCount() int {
	s.t.Helper()
	list, err := s.client().Sessions(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	return len(list)
}

func TestOpeningAndQuittingWithoutAMessageCreatesNoSession(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	a := attach(t, s.env())
	a.waitFor(t, "status: new session")
	a.tm.Type("a draft")
	a.key("esc")
	a.tm.Send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if code, stderr := a.quit("ctrl+c"); code != 0 || stderr != "" {
		t.Errorf("exit %d, stderr %q; want 0 and nothing", code, stderr)
	}
	if n := s.sessionCount(); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, text := range a.shown {
		for line := range strings.Lines(text) {
			if status, ok := strings.CutPrefix(line, "status: "); ok && status != "new session" {
				t.Errorf("the status bar showed %q", status)
			}
		}
	}
}

func TestTheWindowTitleIsRightBeforeTheSessionExists(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "[" + filepath.Base(s.Home) + "] New session"},
		{[]string{"--title", "Fix login", "--cwd", s.dir}, "[" + filepath.Base(s.dir) + "] Fix login"},
	} {
		a := attach(t, s.env(), test.args...)
		if code, stderr := a.quit("ctrl+d"); code != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		if got := a.model.View().WindowTitle; got != test.want {
			t.Errorf("%q: got %q, want %q", test.args, got, test.want)
		}
	}
}

func TestTheFirstMessageCreatesTheSessionWithTheFlags(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	system := filepath.Join(s.dir, "system.md")
	if err := os.WriteFile(system, []byte("Be brief."), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(s.dir, "work")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	a := attach(t, s.env(), "--title", "My work", "--runtime", "scripted", "--model", "my-model", "--effort", "low", "--cwd", cwd, "--system", system, "--script", s.script("reply-input\n---\nreply-input\n"))
	a.waitFor(t, "status: new session")
	if n := s.sessionCount(); n != 0 {
		t.Fatalf("%d sessions before the first message", n)
	}
	a.typeLine("one")
	text := a.waitFor(t, "you: one\n● user: one\n· ", barOf(a.id(), "my-model · context 100%"))
	if strings.Contains(text, "new session") {
		t.Errorf("got:\n%s", text)
	}
	a.typeLine("two")
	a.waitFor(t, "you: two\n● user: two\n· ")

	id := a.id()
	session, err := s.client().Session(t.Context(), id)
	if want := (api.Session{SessionID: id, Title: "My work", Runtime: "scripted", Model: "my-model", Effort: "low", Cwd: cwd, SystemPrompt: "test base prompt\n\nBe brief.", SpawnedBy: "none", Status: "idle", Home: s.Home}); err != nil || session != want {
		t.Errorf("got %+v, %v; want %+v", session, err, want)
	}
	if shown, err := s.client().Call(t.Context(), "GET", "/sessions/"+id, nil); err != nil || !strings.Contains(string(shown), `Be brief."`) {
		t.Errorf("the system prompt lacks the --system text: %s, %v", shown, err)
	}
	if code, stderr := a.quit("ctrl+d"); code != 0 || stderr != "session "+id+" keeps running; reattach with: hark tui "+id+"\n" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestARefusedSessionKeepsTheDraftAndCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	cwd := filepath.Join(s.dir, "work")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	shot := picture(t, 30, 20, color.White)
	a := attachWith(t, s.env(), func() ([]byte, error) { return shot, nil }, "--runtime", "scripted", "--script", s.script("reply-input\n"), "--cwd", cwd)
	a.waitFor(t, "status: new session")
	if err := os.Remove(cwd); err != nil {
		t.Fatal(err)
	}
	a.tm.Type("look at ")
	a.key("ctrl+v")
	a.waitFor(t, "pasted: [image 1]")
	a.key("enter")
	a.waitFor(t, "alert: the session wasn't created: cwd "+cwd+" does not exist", "pasted: [image 1]", "status: new session")
	if n := s.sessionCount(); n != 0 {
		t.Errorf("%d sessions after the refusal", n)
	}

	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	a.tm.Type(" now")
	a.key("enter")
	if text := a.waitFor(t, "you: look at [image 1] now", "● user: look at [image 1] now", barOf(a.id(), "scripted")); strings.Contains(text, "alert:") || strings.Contains(text, "pasted:") {
		t.Errorf("got:\n%s", text)
	}
}

// front passes on to the server every request that answer doesn't answer itself.
func front(t *testing.T, s *testServer, answer func(http.ResponseWriter, *http.Request) bool) string {
	t.Helper()
	target, err := url.Parse(s.address)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	proxied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !answer(w, r) {
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(func() {
		proxied.CloseClientConnections()
		proxied.Close()
	})
	return proxied.URL
}

func TestAMessageThatFailsAfterItsSessionWasCreatedIsSentAgainToThatSession(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	var on atomic.Bool
	on.Store(true)
	env := s.env()
	env["HARK_SERVER"] = front(t, s, func(w http.ResponseWriter, r *http.Request) bool {
		if !on.Load() || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/messages") {
			return false
		}
		http.Error(w, "out of order", http.StatusServiceUnavailable)
		return true
	})
	a := attach(t, env, "--runtime", "scripted", "--script", s.script("reply-input\n"))
	a.waitFor(t, "status: new session")
	a.typeLine("hello")
	a.waitFor(t, "you: hello (not sent: ", barOf(a.id(), "scripted · context 100%"))
	id := a.id()
	on.Store(false)
	a.wait(t, "retry", func(text string) bool {
		if !strings.Contains(text, "(not sent: ") {
			return true
		}
		// The window can be live before it has the session's first events, and then asks for another Ctrl-R.
		a.tm.Send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
		time.Sleep(50 * time.Millisecond)
		return false
	})
	if text := a.waitFor(t, "you: hello\n● user: hello\n· "); strings.Contains(text, "not sent") {
		t.Errorf("got:\n%s", text)
	}
	if got := s.await(id, "message-received", 1); !strings.Contains(string(got[0].Data), `"hello"`) {
		t.Errorf("got %s", got[0].Data)
	}
	if n := s.sessionCount(); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
	if code, stderr := a.quit("ctrl+d"); code != 0 || !strings.Contains(stderr, "reattach with: hark tui "+id) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func newSessionModel(t *testing.T, a serverAPI) *model {
	t.Helper()
	m := newModel(t.Context(), a, "hark-tui", api.Session{})
	m.observe = func(string) {}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

func TestTheInputWorksWhileTheSessionIsCreated(t *testing.T) {
	f := &fakeAPI{newID: "s1", id: "m1", titles: map[string]string{"s1": ""}}
	m := newSessionModel(t, f)
	m.pasteImage(t, picture(t, 8, 8, color.White))
	m.typed(" first")
	_, paste := m.Update(ctrlV)
	_, create := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.snapshot, "you: [image 1] first (sending…)") || !strings.Contains(m.snapshot, "status: creating the session…") || m.input.Value() != "" || len(m.draft) != 0 {
		t.Fatalf("input %q, got:\n%s", m.input.Value(), m.snapshot)
	}
	m.typed("next")
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.Update(tea.PasteMsg{Content: "t "})
	m.Update(result(paste))
	if m.input.Value() != "next [image 2]" || !slices.Equal(m.draftNumbers(), []int{2}) {
		t.Fatalf("input %q, draft %v", m.input.Value(), m.draftNumbers())
	}

	_, send := m.Update(result(create))
	m.Update(result(send))
	if m.input.Value() != "next [image 2]" || len(m.draft) != 1 {
		t.Errorf("the draft didn't survive: %q, %v", m.input.Value(), m.draftNumbers())
	}
	if len(f.created) != 1 || !slices.Equal(f.sent, []string{"[image 1] first"}) || len(f.images[0]) != 1 {
		t.Errorf("created %v, sent %q with %d images; want one of each", f.created, f.sent, len(f.images))
	}
}

func TestARefusalPutsTheMessagesBackBeforeWhatWasTypedSince(t *testing.T) {
	f := &fakeAPI{createErr: errors.New("no")}
	m := newSessionModel(t, f)
	pictures := [][]byte{picture(t, 8, 8, color.White), picture(t, 8, 8, color.Black)}
	m.pasteImage(t, pictures[0])
	_, create := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.enter("second\nmessage") != nil && len(f.created) > 0 {
		t.Error("a second Enter created another session")
	}
	m.typed("a draft ")
	m.pasteImage(t, pictures[1])
	m.input.SetCursorColumn(2)
	m.Update(result(create))
	m.typed("late ")
	if got, want := m.input.Value(), "[image 1]\nsecond\nmessage\na late draft [image 2]"; got != want || len(m.pending) != 0 || !m.isNew() {
		t.Fatalf("input %q, want %q; %d still being sent", got, want, len(m.pending))
	}
	for i, d := range m.draft {
		if d.number != i+1 || !bytes.Equal(d.data, pictures[i]) || m.thumbs[d.id] == nil {
			t.Errorf("draft image %d is number %d, or another picture", i, d.number)
		}
	}

	f.createErr, f.newID = nil, "s1"
	_, create = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, send := m.Update(result(create))
	result(send)
	if len(f.created) != 2 || len(f.sent) != 1 || len(f.images[0]) != 2 {
		t.Errorf("created %d times, sent %q", len(f.created), f.sent)
	}
}

func TestQuittingWhileTheSessionIsCreatedWorks(t *testing.T) {
	m := newSessionModel(t, &fakeAPI{})
	m.enter("hello")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}); cmd == nil || m.ctx.Err() == nil {
		t.Error("Ctrl-C doesn't quit")
	}
}

func TestTheStatusBarOfANewSessionShowsOnlyWhatIsForEverything(t *testing.T) {
	f := &fakeAPI{createErr: errors.New("no"), titles: map[string]string{"s1": ""}}
	m := newSessionModel(t, f)
	m.now = func() time.Time { return time.Unix(0, 0) }
	bar := func(when, plain, drawn string) {
		t.Helper()
		if got := m.statusText(); got != plain {
			t.Errorf("%s: got %q, want %q", when, got, plain)
		}
		rows := strings.Split(ansi.Strip(m.View().Content), "\n")
		if got := strings.TrimSpace(rows[len(rows)-1]); got != drawn {
			t.Errorf("%s: drawn as %q, want %q", when, got, drawn)
		}
	}
	bar("opened", "new session", "new session")
	m.Update(changesMsg{changes: []change{
		{listed: tally{"a": {running: true}, "b": {}, "w": {parent: "s1", running: true}}},
	}})
	bar("with other sessions", "new session", "new session")
	create := m.enter("hello")
	bar("creating", "creating the session…", "creating the session…")
	m.Update(result(create))
	bar("refused", "new session", "new session")

	f.createErr, f.newID = nil, "s1"
	m.Update(result(m.enter("hello")))
	right := workersIcon + " 1 (1) · " + battery(100) + " 100%"
	left := idIcon + " s1" + dotSep + "connecting…"
	bar("created", "session s1 · connecting…   workers 1 (1) · context 100%", left+strings.Repeat(" ", 78-ansi.StringWidth(left)-ansi.StringWidth(right))+right)
}

func TestARefusalIsReadableAt80Columns(t *testing.T) {
	why := "cwd /home/you/" + strings.Repeat("a-long-folder/", 9) + "work does not exist"
	m := newSessionModel(t, &fakeAPI{createErr: errors.New(why)})
	m.Update(result(m.enter("hello")))
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(rows) != 24 {
		t.Errorf("the screen is %d rows, want 24", len(rows))
	}
	var shown strings.Builder
	for _, row := range rows {
		if ansi.StringWidth(row) > 80 {
			t.Errorf("a row is too wide: %q", row)
		}
		shown.WriteString(strings.ReplaceAll(row, " ", ""))
	}
	if !strings.Contains(shown.String(), strings.ReplaceAll("the session wasn't created: "+why, " ", "")) {
		t.Errorf("the reason is cut:\n%s", strings.Join(rows, "\n"))
	}
	for height := 1; height < 30; height++ {
		m.Update(tea.WindowSizeMsg{Width: 40, Height: height})
		if got := strings.Count(m.View().Content, "\n") + 1; got > max(height, 4) {
			t.Errorf("at height %d the screen is %d rows", height, got)
		}
	}
}

// hold waits for the gate, or the test's end: a test that failed would otherwise hang on closing its server.
func hold(t *testing.T, gate chan struct{}) {
	select {
	case <-gate:
	case <-t.Context().Done():
	}
}

// slowCreation holds each request for a new session until the gate opens.
func slowCreation(t *testing.T, s *testServer, gate chan struct{}) map[string]string {
	t.Helper()
	env := s.env()
	env["HARK_SERVER"] = front(t, s, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost && r.URL.Path == "/sessions" {
			hold(t, gate)
		}
		return false
	})
	return env
}

func TestMessagesEnteredDuringASlowCreationAreSentInOrderAndTheDraftStays(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	gate := make(chan struct{})
	a := attach(t, slowCreation(t, s, gate), "--runtime", "scripted", "--script", s.script("reply-input\n---\nreply-input\n---\nreply-input\n"))
	a.waitFor(t, "status: new session")
	a.typeLine("first msg")
	a.typeLine("second msg")
	a.typeLine("third msg")
	a.tm.Type("a draft")
	a.waitFor(t, "you: first msg (sending…)", "you: second msg (sending…)", "you: third msg (sending…)")
	close(gate)
	id := a.id()
	received := s.await(id, "message-received", 3)
	for i, want := range []string{`"first msg"`, `"second msg"`, `"third msg"`} {
		if !strings.Contains(string(received[i].Data), want) {
			t.Errorf("message %d is %s, want %s", i+1, received[i].Data, want)
		}
	}
	a.wait(t, "end of sending", func(text string) bool { return !strings.Contains(text, "sending") })
	a.key("enter")
	if got := s.await(id, "message-received", 4); !strings.Contains(string(got[3].Data), `"a draft"`) {
		t.Errorf("the draft was sent as %s", got[3].Data)
	}
	if n := s.sessionCount(); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
}

func TestAMessageEnteredWhileTheQueueGoesOutJoinsItsEnd(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	gate, second := make(chan struct{}), make(chan struct{})
	var sends atomic.Int32
	env := s.env()
	env["HARK_SERVER"] = front(t, s, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method != http.MethodPost:
		case r.URL.Path == "/sessions":
			hold(t, gate)
		case strings.HasSuffix(r.URL.Path, "/messages") && sends.Add(1) == 2:
			hold(t, second)
		}
		return false
	})
	a := attach(t, env, "--runtime", "scripted", "--script", s.script("reply-input\n"))
	a.waitFor(t, "status: new session")
	for _, text := range []string{"one", "two", "three"} {
		a.typeLine(text)
	}
	a.waitFor(t, "you: three (sending…)")
	close(gate)
	id := a.id()
	s.await(id, "message-received", 1)
	a.typeLine("four")
	// The reply to one may already be there, below two.
	a.wait(t, "four at the end of the queue", func(text string) bool {
		_, after, found := strings.Cut(text, "you: two (sending…)\n")
		return found && strings.Contains(after, "you: three (sending…)\nyou: four (sending…)")
	})
	close(second)
	for i, e := range s.await(id, "message-received", 4) {
		if want := []string{`"one"`, `"two"`, `"three"`, `"four"`}[i]; !strings.Contains(string(e.Data), want) {
			t.Errorf("message %d is %s, want %s", i+1, e.Data, want)
		}
	}
	if n := sends.Load(); n != 4 {
		t.Errorf("%d sends, want 4", n)
	}
}

// queueing is a model whose session was just created with one, two and three entered meanwhile. one is being sent.
func queueing(t *testing.T, f *fakeAPI) (*model, func(id string, err error)) {
	t.Helper()
	f.newID, f.titles = "s1", map[string]string{"s1": ""}
	m := newSessionModel(t, f)
	create := m.enter("one")
	m.enter("two")
	m.enter("three")
	m.Update(result(create))
	return m, func(id string, err error) {
		t.Helper()
		m.Update(sentMsg{send: m.queue[0], messageID: id, err: err})
	}
}

func (m *model) checkOrder(t *testing.T, when string, want ...string) {
	t.Helper()
	last := -1
	for _, w := range want {
		at := strings.Index(m.snapshot, w)
		if at <= last || strings.Count(m.snapshot, w) != 1 {
			t.Errorf("%s: %q isn't shown once and in order:\n%s", when, w, m.snapshot)
			return
		}
		last = at
	}
}

func turnStarts(position int64, ids string) client.Event {
	return client.Event{Event: api.Event{Position: position, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":["` + ids + `"]}`)}}
}

func turnEnds(position int64) client.Event {
	return client.Event{Event: api.Event{Position: position, Type: "turn-ended.v1", Data: jsontext.Value(`{"reason":"completed","errors":[]}`)}}
}

func TestAQueuedMessageThatFailsStaysBetweenTheOnesAroundIt(t *testing.T) {
	const failed = "you: two (not sent: boom)"
	t.Run("the answer before the event", func(t *testing.T) {
		m, answer := queueing(t, &fakeAPI{})
		answer("m1", nil)
		answer("", errors.New("boom"))
		m.checkOrder(t, "before the events", "you: one", failed, "you: three (sending…)")
		m.events(received(1, "m1", "one"))
		m.checkOrder(t, "one recorded", "you: one", failed, "you: three (sending…)")
		answer("m3", nil)
		m.events(turnStarts(2, "m1"), received(3, "m3", "three"), turnEnds(4), turnStarts(5, "m3"))
		m.checkOrder(t, "all recorded", "you: one", failed, "you: three")
	})
	t.Run("the event before the answer", func(t *testing.T) {
		m, answer := queueing(t, &fakeAPI{})
		m.events(received(1, "m1", "one"), turnStarts(2, "m1"))
		answer("m1", nil)
		answer("", errors.New("boom"))
		m.events(received(3, "m3", "three"))
		answer("m3", nil)
		m.checkOrder(t, "three queued", "you: one", failed, "you: three (queued)")
		m.events(turnEnds(4), turnStarts(5, "m3"))
		m.checkOrder(t, "three started", "you: one", failed, "you: three")
	})
	t.Run("the last, after one that waits for its turn", func(t *testing.T) {
		m, answer := queueing(t, &fakeAPI{})
		m.events(received(1, "m1", "one"), turnStarts(2, "m1"))
		answer("m1", nil)
		m.events(received(3, "m2", "two"))
		answer("m2", nil)
		answer("", errors.New("boom"))
		m.checkOrder(t, "two queued", "you: one", "you: two (queued)", "you: three (not sent: boom)")
		m.events(turnEnds(4), turnStarts(5, "m2"), turnEnds(6))
		m.checkOrder(t, "two done", "you: one", "you: two", "you: three (not sent: boom)")
	})
}

func TestAQueuedMessageWithTheTextOfOneThatWasRecordedIsStillShownWhenItFails(t *testing.T) {
	m := newSessionModel(t, &fakeAPI{newID: "s1"})
	create := m.enter("yes")
	m.enter("yes")
	m.Update(result(create))
	m.Update(sentMsg{send: m.queue[0], messageID: "m1"})
	mine := received(1, "m1", "yes")
	mine.Metadata = jsontext.Value(`{"actor":"user","client":"hark-tui"}`)
	m.events(mine)
	m.Update(sentMsg{send: m.queue[0], err: errors.New("boom")})
	m.checkOrder(t, "the second failed", "you: yes\n", "you: yes (not sent: boom)")
}

type addressedAPI struct {
	fakeAPI
	sentTo []string
}

func (f *addressedAPI) Send(ctx context.Context, id, text string, images ...api.Image) (string, error) {
	f.sentTo = append(f.sentTo, id)
	return f.fakeAPI.Send(ctx, id, text, images...)
}

func TestTheWholeQueueGoesToTheCreatedSession(t *testing.T) {
	f := &addressedAPI{fakeAPI: fakeAPI{newID: "s1"}}
	m := newSessionModel(t, f)
	create := m.enter("one")
	m.enter("two")
	m.enter("three")
	_, cmd := m.Update(result(create))
	for len(m.queue) > 0 {
		_, cmd = m.Update(result(cmd))
	}
	if !slices.Equal(f.sentTo, []string{"s1", "s1", "s1"}) || !slices.Equal(f.sent, []string{"one", "two", "three"}) {
		t.Errorf("sent %q to %q", f.sent, f.sentTo)
	}
}

func TestTextTypedDuringASlowCreationThatIsRefusedStays(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	gate := make(chan struct{})
	a := attach(t, slowCreation(t, s, gate), "--runtime", "scripted")
	a.waitFor(t, "status: new session")
	a.typeLine("slow first")
	a.tm.Type("typed while creating")
	close(gate)
	a.waitFor(t, "alert: the session wasn't created: the scripted runtime needs --script")
	if code, stderr := a.quit("ctrl+c"); code != 0 || stderr != "" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if got := a.model.input.Value(); got != "slow first\ntyped while creating" {
		t.Errorf("the input holds %q", got)
	}
	if n := s.sessionCount(); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}
}

type silentCreate struct{ fakeAPI }

func (silentCreate) NewSession(ctx context.Context, _ api.NewSession) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestACreationWithoutAnAnswerFailsAndKeepsTheText(t *testing.T) {
	m := newSessionModel(t, &silentCreate{})
	m.timeout = 1
	m.Update(result(m.enter("hello")))
	if !strings.Contains(m.snapshot, "alert: the session wasn't created: no answer from the server") || m.input.Value() != "hello" || !m.isNew() || m.creating {
		t.Errorf("input %q:\n%s", m.input.Value(), m.snapshot)
	}
}

func TestACreatedSessionThatCantBeReadIsStillUsed(t *testing.T) {
	f := &fakeAPI{newID: "s1", err: errors.New("boom")}
	m := newSessionModel(t, f)
	m.request.Model = "opus"
	m.Update(result(m.enter("hello")))
	if m.session.SessionID != "s1" || len(m.pending) != 1 || !strings.Contains(m.snapshot, "opus") || strings.Contains(m.snapshot, "new session") {
		t.Errorf("session %+v:\n%s", m.session, m.snapshot)
	}
}
