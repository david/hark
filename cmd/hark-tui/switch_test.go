package main

import (
	"encoding/json/jsontext"
	"errors"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"hark/client"
)

func switchTo(position int64, id string) client.Event {
	return client.Event{Position: position, Type: switchEvent, Data: jsontext.Value(`{"sessionId":"s1","payload":{"sessionId":"` + id + `"}}`)}
}

// ask is a switch event sent to the window, and the answer to its lookup.
func (m *model) ask(id string) {
	look, _ := m.switchAsked(switchTo(0, id))
	m.Update(look())
}

func switching(t *testing.T) (*model, *addressedAPI) {
	t.Helper()
	f := &addressedAPI{}
	f.titles = map[string]string{"s1": "First", "s2": "Second\x1b]0;x\x07", "s3": ""}
	m := testModel(t, f)
	m.session.Title, m.session.Cwd = "First", "/home/you/acme/main"
	m.Update(streamMsg{feed: m.feed, state: client.Live})
	return m, f
}

func (m *model) shows(t *testing.T, when, id string) {
	t.Helper()
	if m.session.SessionID != id {
		t.Errorf("%s: the window shows %s, want %s:\n%s", when, m.session.SessionID, id, m.snapshot)
	}
}

func TestASwitchWaitsForTheTextInTheInput(t *testing.T) {
	const waiting = `switching to "Second ]0;x " once the input is empty`
	t.Run("deleted", func(t *testing.T) {
		m, _ := switching(t)
		m.typed("hi")
		m.ask("s2")
		m.shows(t, "with text", "s1")
		if !strings.Contains(m.snapshot, waiting) || !strings.Contains(m.View().Content, waiting) {
			t.Errorf("the status bar doesn't say what waits:\n%s", m.snapshot)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		m.shows(t, "with a letter left", "s1")
		m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		m.shows(t, "emptied", "s2")
		if strings.Contains(m.snapshot, "switching to") {
			t.Errorf("the status bar still says so:\n%s", m.snapshot)
		}
	})
	t.Run("sent", func(t *testing.T) {
		m, f := switching(t)
		m.input.SetValue("for the first")
		m.ask("s2")
		m.shows(t, "with text", "s1")
		_, send := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m.shows(t, "sent", "s2")
		m.Update(result(send))
		if !slices.Equal(f.asked, []string{"send s1"}) || !slices.Equal(f.texts, []string{"for the first"}) {
			t.Errorf("asked %q with %q", f.asked, f.texts)
		}
		if len(m.pending) != 0 || len(m.left["s1"].pending) != 1 {
			t.Error("the message is shown in the other session")
		}
	})
	t.Run("only blanks", func(t *testing.T) {
		m, _ := switching(t)
		m.input.SetValue(" \n")
		m.ask("s2")
		m.shows(t, "with nothing to send", "s2")
		if m.input.Value() != "" {
			t.Errorf("input %q", m.input.Value())
		}
	})
}

func TestASwitchWaitsForPicturesAndForTheClipboard(t *testing.T) {
	shot := picture(t, 8, 8, color.White)
	t.Run("a picture", func(t *testing.T) {
		m, _ := switching(t)
		m.pasteImage(t, shot)
		m.ask("s2")
		m.shows(t, "with a picture", "s1")
		m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		m.shows(t, "deleted", "s2")
	})
	t.Run("a picture being read", func(t *testing.T) {
		m, _ := switching(t)
		m.paster = func() ([]byte, error) { return shot, nil }
		_, paste := m.Update(ctrlV)
		m.ask("s2")
		m.shows(t, "while it is read", "s1")
		m.Update(result(paste))
		m.shows(t, "once it is in the input", "s1")
		if len(m.draft) != 1 {
			t.Error("the picture is lost")
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		m.shows(t, "deleted", "s2")
	})
	t.Run("a picture that can't be read", func(t *testing.T) {
		m, _ := switching(t)
		m.paster = func() ([]byte, error) { return shot, nil }
		m.Update(ctrlV)
		m.ask("s2")
		m.shows(t, "while it is read", "s1")
		_, cmd := m.Update(clipboardMsg{attachment: m.attachment, err: errors.New("too big")})
		m.shows(t, "refused", "s2")
		if !strings.Contains(m.snapshot, "the image wasn't pasted: too big") || cmd == nil {
			t.Errorf("the reason isn't shown:\n%s", m.snapshot)
		}
		m.Update(noticeExpired(m.noticeID))
		if strings.Contains(m.snapshot, "wasn't pasted") {
			t.Errorf("the reason stays:\n%s", m.snapshot)
		}
	})
	for name, paster := range map[string]func() ([]byte, error){"text": func() ([]byte, error) { return nil, nil }, "text without a tool for pictures": nil} {
		t.Run(name, func(t *testing.T) {
			m, _ := switching(t)
			m.paster = paster
			_, paste := m.Update(ctrlV)
			if paster != nil {
				_, paste = m.Update(clipboardMsg{attachment: m.attachment, key: ctrlV})
			}
			if paste == nil || m.pasting != 1 {
				t.Fatalf("%d reads of the clipboard under way, want 1", m.pasting)
			}
			m.ask("s2")
			m.shows(t, "while it is read", "s1")
			// What the textarea makes of the clipboard's text, without reading this machine's.
			m.Update(clipboardTextMsg{tea.PasteMsg{Content: "pasted"}})
			m.shows(t, "once it is in the input", "s1")
			if m.input.Value() != "pasted" {
				t.Errorf("input %q", m.input.Value())
			}
		})
	}
}

func TestTheLatestSwitchCounts(t *testing.T) {
	m, _ := switching(t)
	m.typed("x")
	m.ask("s2")
	m.ask("s3")
	if !strings.Contains(m.snapshot, "switching to session s3 once") || strings.Contains(m.snapshot, "Second") {
		t.Errorf("got:\n%s", m.snapshot)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.shows(t, "emptied", "s3")

	m, _ = switching(t)
	slow, _ := m.switchAsked(switchTo(0, "s2"))
	m.ask("s3")
	m.Update(slow())
	m.shows(t, "the first one's lookup came last", "s3")

	m, _ = switching(t)
	m.typed("x")
	m.ask("s2")
	m.ask("s1")
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.shows(t, "asked to stay after all", "s1")
}

func TestASwitchThatCantBeDoneLeavesTheWindow(t *testing.T) {
	m, _ := switching(t)
	m.ask("gone")
	m.shows(t, "a missing session", "s1")
	if !strings.Contains(m.snapshot, "can't switch: session gone not found") {
		t.Errorf("got:\n%s", m.snapshot)
	}
	m.events(client.Event{Type: switchEvent, Data: jsontext.Value(`{"payload":{}}`)})
	m.shows(t, "no session named", "s1")
	if !strings.Contains(m.snapshot, "can't switch: the request names no session") {
		t.Errorf("got:\n%s", m.snapshot)
	}
}

func TestAStoredSwitchIsIgnored(t *testing.T) {
	m, _ := switching(t)
	m.events(switchTo(1, "s2"))
	if m.switches != 0 || m.conv.Last() != 1 {
		t.Errorf("%d switches asked for, last event %d", m.switches, m.conv.Last())
	}
	m.shows(t, "a stored event", "s1")
}

func TestAfterASwitchTheTitleAndTheStatusAreTheNewSessions(t *testing.T) {
	m, _ := switching(t)
	m.tally = tally{"s1": {}, "a": {parent: "s1"}, "b": {parent: "s1"}, "s2": {}, "w": {parent: "s2", running: true}}
	first := m.feed
	titled := func(id, title string) client.Event {
		return client.Event{Position: 5, Type: "session-titled.v1", Data: jsontext.Value(`{"sessionId":"` + id + `","title":"` + title + `"}`)}
	}
	m.targeted(targetMsg{session: client.Session{SessionID: "s2", Title: "Second", Cwd: "/home/you/other/main", Model: "haiku"}})
	m.Update(nil)
	if got, want := m.statusText(), "sessions 2 (1) · connecting…   workers 1 (1) · haiku · context 100%"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	m.Update(streamMsg{feed: first, events: []client.Event{titled("s1", "Renamed later")}})
	if got := m.View().WindowTitle; got != "[other] Second" {
		t.Errorf("title %q", got)
	}
	m.events(titled("s2", "Second renamed"))
	if got := m.View().WindowTitle; got != "[other] Second renamed" {
		t.Errorf("title %q", got)
	}
}

func TestAMessageThatFailsAsTheWindowSwitchesIsToldOfAndCanBeSentAfterGoingBack(t *testing.T) {
	const told = `unsent message in "First"`
	fail := errors.New("boom")
	setUp := func(t *testing.T) (*model, *addressedAPI, sentMsg) {
		m, f := switching(t)
		m.enter("hello")
		return m, f, sentMsg{attachment: m.attachment, send: m.pending[0], err: fail}
	}
	back := func(t *testing.T, m *model, f *addressedAPI) {
		t.Helper()
		m.ask("s1")
		m.shows(t, "back", "s1")
		if !strings.Contains(m.snapshot, "you: hello (not sent: boom)") {
			t.Fatalf("the message is lost:\n%s", m.snapshot)
		}
		m.Update(streamMsg{feed: m.feed, state: client.Live})
		_, check := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
		_, send := m.Update(result(check))
		result(send)
		if got := f.asked[len(f.asked)-1]; got != "send s1" || f.texts[len(f.texts)-1] != "hello" {
			t.Errorf("Ctrl-R did %q with %q", f.asked, f.texts)
		}
		m.ask("s2")
		m.shows(t, "sent, then switched", "s2")
		if strings.Contains(m.snapshot, "unsent") {
			t.Errorf("the status bar still says so:\n%s", m.snapshot)
		}
	}
	t.Run("before", func(t *testing.T) {
		m, f, failed := setUp(t)
		m.Update(failed)
		m.ask("s2")
		if !strings.Contains(m.snapshot, told) {
			t.Errorf("got:\n%s", m.snapshot)
		}
		m.ask("s3")
		if !strings.Contains(m.snapshot, told) {
			t.Errorf("after another switch:\n%s", m.snapshot)
		}
		back(t, m, f)
	})
	t.Run("after", func(t *testing.T) {
		m, f, failed := setUp(t)
		m.ask("s2")
		if got := m.unsentElsewhere(); !slices.Equal(got, []string{"a message to session s1 may not have been sent: hello"}) {
			t.Errorf("on quitting before the answer: %q", got)
		}
		m.Update(failed)
		if !strings.Contains(m.snapshot, `not sent to "First": boom`) {
			t.Errorf("the reason isn't shown:\n%s", m.snapshot)
		}
		m.Update(noticeExpired(m.noticeID))
		if !strings.Contains(m.snapshot, told) || !strings.Contains(m.View().Content, told) {
			t.Errorf("got:\n%s", m.snapshot)
		}
		if got := m.unsentElsewhere(); !slices.Equal(got, []string{"a message to session s1 wasn't sent: hello"}) {
			t.Errorf("on quitting: %q", got)
		}
		back(t, m, f)
	})
}

func TestAMessageTheSessionShowedIsntCalledUnsentWhenItsAnswerIsLost(t *testing.T) {
	m, _ := switching(t)
	m.enter("hello")
	lost := sentMsg{attachment: m.attachment, send: m.pending[0], err: errors.New("no answer from the server")}
	m.events(client.Event{Position: 1, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"m1","from":"user","text":"hello"}`), Metadata: jsontext.Value(`{"actor":"user","client":"hark-tui"}`)})
	if len(m.pending) != 0 {
		t.Fatal("the event didn't settle the message")
	}
	m.ask("s2")
	m.Update(lost)
	if strings.Contains(m.snapshot, "sent") || len(m.unsentElsewhere()) != 0 {
		t.Errorf("on quitting %q, now:\n%s", m.unsentElsewhere(), m.snapshot)
	}
}

func TestTheStatusBarNamesEverySessionWithAnUnsentMessage(t *testing.T) {
	const a, b, c = "00000000-0000-7000-8000-00000000000a", "00000000-0000-7000-8000-00000000000b", "00000000-0000-7000-8000-00000000000c"
	long := strings.Repeat("Rework the parser ", 5)
	for _, test := range []struct {
		name   string
		width  int
		titles map[string]string
		failed int
		want   string
	}{
		{"one", 80, map[string]string{a: "First"}, 1, `unsent message in "First"`},
		{"two messages in one", 80, map[string]string{a: "First"}, 2, `unsent messages in "First"`},
		{"two sessions", 80, map[string]string{a: "First", b: "Second"}, 1, `unsent messages in "First", "Second"`},
		{"a long title", 80, map[string]string{a: long}, 1, `unsent message in "Rework the parser R…"`},
		{"three sessions", 80, map[string]string{a: "First", b: "Fix the login page", c: "Third"}, 1, `unsent messages in "First", "Fix the…", "Third"`},
		{"three sessions, wide", 200, map[string]string{a: "First", b: "Fix the login page", c: "Third"}, 1, `unsent messages in "First", "Fix the login page", "Third"`},
		{"untitled", 80, map[string]string{a: ""}, 1, `unsent message in session …0000000a`},
		{"the same title", 200, map[string]string{a: "Same", b: "Same"}, 1, `unsent messages in "Same" …0000000a, "Same" …0000000b`},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, _ := switching(t)
			m.left["quiet"] = newAttachment(client.Session{SessionID: "quiet", Title: "Quiet"})
			for id, title := range test.titles {
				left := newAttachment(client.Session{SessionID: id, Title: title})
				for range test.failed {
					left.pending = append(left.pending, &pendingSend{text: "x", err: errors.New("boom")})
				}
				m.left[id] = left
			}
			m.Update(tea.WindowSizeMsg{Width: test.width, Height: 24})
			m.say("a notice that is long enough to need the rest of the bar and more")
			m.Update(nil)
			if got := m.unsentText(); got != test.want {
				t.Errorf("got %s, want %s", got, test.want)
			}
			if !strings.Contains(m.View().Content, test.want) {
				t.Errorf("cut off on screen:\n%s", m.View().Content)
			}
		})
	}
}

func TestAWindowDoesntSwitchToASessionThatCouldntSwitchItBack(t *testing.T) {
	refused := func(t *testing.T, m *model, status string) {
		t.Helper()
		m.shows(t, status, "s1")
		if want := "can't switch: session s2 is " + status + ", so its agent couldn't switch the window back; hark tui s2 in another window shows it"; !strings.Contains(m.snapshot, want) {
			t.Errorf("want %q, got:\n%s", want, m.snapshot)
		}
	}
	for _, status := range []string{"killed", "archived"} {
		t.Run(status, func(t *testing.T) {
			m, f := switching(t)
			f.statuses = map[string]string{"s2": status}
			m.ask("s2")
			refused(t, m, status)
		})
		t.Run(status+" since it was shown", func(t *testing.T) {
			m, f := switching(t)
			m.ask("s2")
			m.ask("s1")
			f.statuses = map[string]string{"s2": status}
			m.ask("s2")
			refused(t, m, status)
		})
		t.Run(status+" while the switch waits", func(t *testing.T) {
			m, _ := switching(t)
			m.typed("x")
			m.ask("s2")
			m.Update(changesMsg{[]change{{kind: "session-created", id: "s2"}}})
			if m.due == nil {
				t.Fatal("the switch was dropped early")
			}
			m.Update(changesMsg{[]change{{kind: "session-" + status, id: "s2"}}})
			refused(t, m, status)
			m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
			m.shows(t, "emptied", "s1")
		})
	}
}

func TestAMessageTypedInAForkIsntTakenForAnInheritedOneWithTheSameText(t *testing.T) {
	m, _ := switching(t)
	m.ask("s2")
	m.enter("continue")
	failed := sentMsg{attachment: m.attachment, send: m.pending[0], err: errors.New("boom")}
	from := func(position int64, session, id string) client.Event {
		return client.Event{Position: position, Type: "message-received.v1", Data: jsontext.Value(`{"sessionId":"` + session + `","messageId":"` + id + `","from":"user","text":"continue"}`), Metadata: jsontext.Value(`{"actor":"user","client":"hark-tui"}`)}
	}
	m.events(from(1, "s1", "m1"))
	if len(m.pending) != 1 {
		t.Fatal("the original's message settled the fork's")
	}
	m.Update(failed)
	if !strings.Contains(m.snapshot, "you: continue (not sent: boom)") {
		t.Errorf("the message is lost:\n%s", m.snapshot)
	}
	m.events(from(2, "s2", "m2"))
	if len(m.pending) != 0 {
		t.Error("its own event didn't settle it")
	}
}
