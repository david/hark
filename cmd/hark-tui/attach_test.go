package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"hark/client"
)

// followedAPI sends one event on each session's stream, then tells when the stream's context ended.
type followedAPI struct {
	fakeAPI
	ended chan string
}

func (f *followedAPI) Follow(ctx context.Context, path string, since int64, onEvent func(client.Event) error, _ func(client.State, error)) error {
	followed := fmt.Sprintf("%s since %d", path, since)
	onEvent(received(since+1, fmt.Sprintf("e%d", since+1), followed))
	<-ctx.Done()
	f.ended <- followed
	return ctx.Err()
}

func other() *attachment {
	return newAttachment(client.Session{SessionID: "s2", Model: "haiku"})
}

func TestAttachShowsOnlyTheNewSessionAndGoingBackResumesTheOld(t *testing.T) {
	f := &followedAPI{ended: make(chan string, 3)}
	m := testModel(t, f)
	first := m.attachment
	m.Update(m.follow()())
	m.Update(streamMsg{feed: m.feed, state: client.Live})
	if !strings.Contains(m.snapshot, "/sessions/s1/events?history=1 since 0") {
		t.Fatalf("set up:\n%s", m.snapshot)
	}
	m.tally = tally{"s1": {}, "s2": {}, "w": {parent: "s2"}}
	m.events(received(2, "long", strings.Repeat("line\\n", 60)), client.Event{Position: 3, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":["long"]}`)})
	f.err = errors.New("boom")
	m.Update(result(m.enter("failed")))
	m.Update(streamMsg{feed: m.feed, state: client.Reconnecting, err: errors.New("gone")})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	m.Update(tea.MouseClickMsg{X: 0, Y: 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 6, Y: 2, Button: tea.MouseLeft})
	m.say("a notice")
	if m.atEnd || !m.sel.shown || m.alertText == "" {
		t.Fatal("set up: not scrolled up with a selection and an alert")
	}

	cmd := m.attach(other())
	m.Update(nil)
	if got := <-f.ended; got != "/sessions/s1/events?history=1 since 0" {
		t.Errorf("ended %q", got)
	}
	if want := "status: sessions 2 · connecting…   workers 1 · haiku · context 100%"; m.snapshot != want {
		t.Errorf("got:\n%s\nwant only %q", m.snapshot, want)
	}
	if view := m.View().Content; strings.Contains(view, "line") || strings.Contains(view, "failed") || strings.Contains(view, "gone") {
		t.Errorf("the old session is still drawn:\n%s", view)
	}
	if m.live || !m.atEnd || m.sel != (selection{}) || m.spinning() {
		t.Errorf("live %t, atEnd %t, selection %+v, spinning %t", m.live, m.atEnd, m.sel, m.spinning())
	}
	m.Update(cmd())
	if !strings.Contains(m.snapshot, "/sessions/s2/events?history=1 since 0") {
		t.Errorf("the new session isn't followed:\n%s", m.snapshot)
	}

	cmd = m.attach(first)
	m.Update(cmd())
	if got := <-f.ended; got != "/sessions/s2/events?history=1 since 0" {
		t.Errorf("ended %q", got)
	}
	if !strings.Contains(m.snapshot, "/sessions/s1/events?history=1 since 3") || !strings.Contains(m.snapshot, "/sessions/s1/events?history=1 since 0") || !strings.Contains(m.snapshot, "failed (not sent: boom)") || strings.Contains(m.snapshot, "/sessions/s2/") {
		t.Errorf("going back:\n%s", m.snapshot)
	}
}

// Two sessions can have had the same number of events and messages not sent, so nothing else tells what is drawn from
// what is to be drawn.
func TestAttachDrawsASessionWithAsManyEventsAsTheOneBefore(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.events(received(1, "m1", "from the first"))
	b := other()
	b.conv.Apply(received(1, "m2", "from the second"))
	if b.conv.Revision() != m.conv.Revision() {
		t.Fatal("set up: the revisions differ")
	}
	m.attach(b)
	m.Update(nil)
	if view := m.View().Content; !strings.Contains(view, "from the second") || strings.Contains(view, "from the first") {
		t.Errorf("got:\n%s", view)
	}
}

func TestLateMessagesOfTheOldSessionDontReachTheNewOne(t *testing.T) {
	old := func(t *testing.T, m *model) (*attachment, *feed) {
		a, f := m.attachment, m.feed
		m.attach(other())
		m.Update(streamMsg{feed: m.feed, state: client.Live})
		return a, f
	}
	unchanged := func(t *testing.T, m *model, msg tea.Msg) {
		t.Helper()
		before := m.snapshot
		_, cmd := m.Update(msg)
		if m.snapshot != before || m.notice != "" || m.input.Value() != "" || !m.live || cmd != nil {
			t.Errorf("after %T, command %t:\n%s\nbefore:\n%s", msg, cmd != nil, m.snapshot, before)
		}
	}
	running := client.Event{Position: 1, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":[]}`)}

	t.Run("the stream", func(t *testing.T) {
		m := testModel(t, &fakeAPI{})
		a, f := old(t, m)
		unchanged(t, m, streamMsg{feed: f, events: []client.Event{received(1, "m1", "late")}})
		unchanged(t, m, streamMsg{feed: f, ended: true, err: errors.New("boom")})
		if a.conv.Last() != 0 {
			t.Error("an event that was dropped counts as seen, so going back would skip it")
		}
	})
	t.Run("a retry", func(t *testing.T) {
		m := testModel(t, &fakeAPI{})
		m.live = true
		m.pending = []*pendingSend{{text: "failed", err: errors.New("boom")}}
		_, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
		a, _ := old(t, m)
		m.pending = []*pendingSend{{text: "the new session's", err: errors.New("boom")}}
		m.Update(nil)
		unchanged(t, m, result(cmd))
		if len(a.pending) != 1 || a.pending[0].err == nil {
			t.Error("the old session's message was sent")
		}
	})
	t.Run("an interrupt", func(t *testing.T) {
		m := testModel(t, &fakeAPI{err: errors.New("boom")})
		m.events(running)
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		old(t, m)
		unchanged(t, m, result(cmd))
	})
	t.Run("a pasted image", func(t *testing.T) {
		m := testModel(t, &fakeAPI{})
		data := picture(t, 8, 8, color.White)
		m.paster = func() ([]byte, error) { return data, nil }
		_, cmd := m.Update(ctrlV)
		old(t, m)
		unchanged(t, m, result(cmd))
		if len(m.draft) != 0 {
			t.Errorf("draft %v", m.draftNumbers())
		}
	})
	t.Run("a message that was sent", func(t *testing.T) {
		m := testModel(t, &fakeAPI{id: "m1"})
		cmd := m.enter("hello")
		a, _ := old(t, m)
		m.events(received(1, "m1", "the new session's"))
		unchanged(t, m, result(cmd))
		if len(a.pending) != 1 || a.pending[0].messageID != "m1" {
			t.Error("the old session's message isn't kept until its event comes")
		}
	})
	t.Run("a message that wasn't", func(t *testing.T) {
		m := testModel(t, &fakeAPI{err: errors.New("boom")})
		cmd := m.enter("hello")
		a, _ := old(t, m)
		m.Update(result(cmd))
		if !strings.Contains(m.snapshot, "not sent to session …s1: boom") || strings.Contains(m.snapshot, "hello") {
			t.Errorf("got:\n%s", m.snapshot)
		}
		if len(a.pending) != 1 || a.pending[0].err == nil {
			t.Error("the old session doesn't show it as not sent")
		}
	})
}

type addressedAPI struct {
	fakeAPI
	asked []string
	texts []string
}

func (f *addressedAPI) Send(_ context.Context, id, text string, _ ...client.Image) (string, error) {
	f.asked, f.texts = append(f.asked, "send "+id), append(f.texts, text)
	return "m1", nil
}

func (f *addressedAPI) Interrupt(_ context.Context, id string) (bool, error) {
	f.asked = append(f.asked, "interrupt "+id)
	return true, nil
}

func (f *addressedAPI) Head(_ context.Context, path string, _ int64) (int64, error) {
	f.asked = append(f.asked, "head "+path)
	return 0, nil
}

func TestCommandsStartedBeforeASwitchGoToTheSessionTheyWereFor(t *testing.T) {
	f := &addressedAPI{}
	m := testModel(t, f)
	m.live = true
	m.events(client.Event{Position: 1, Type: "turn-started.v1", Data: jsontext.Value(`{"messageIds":[]}`)})
	send, interrupt := m.enter("hello"), m.interrupt()
	m.pending[0].err = errors.New("boom")
	retry := m.checkRetry()
	m.attach(other())
	for _, cmd := range []tea.Cmd{send, interrupt, retry} {
		result(cmd)
	}
	if got, want := strings.Join(f.asked, ", "), "send s1, interrupt s1, head /sessions/s1/events"; got != want {
		t.Errorf("asked %q, want %q", got, want)
	}
}
