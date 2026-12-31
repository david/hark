package main

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func (m *model) lifecycle(changes ...change) {
	m.Update(changesMsg{changes: changes})
}

func created(id, parent string) change {
	return change{kind: "session-created", id: id, parent: parent}
}
func happened(kind, id string, messages ...string) change {
	return change{kind: kind, id: id, messages: messages}
}
func queued(id, message string) change         { return happened("message-received", id, message) }
func started(id string, took ...string) change { return happened("turn-started", id, took...) }
func ended(id string) change                   { return happened("turn-ended", id) }
func archived(id string) change                { return happened("session-archived", id) }
func killedSession(id string) change           { return happened("session-killed", id) }
func unarchived(id string) change              { return happened("session-unarchived", id) }

func TestTheStatusBarCountsTheSessionsWorkers(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	if status := m.statusText(); status != "session s1 · connecting…   opus · context 100%" {
		t.Errorf("before any session is counted: %q", status)
	}
	m.conn = ""
	check := func(when, workers string, changes ...change) {
		t.Helper()
		m.lifecycle(changes...)
		want := "session s1   opus · context 100%"
		if workers != "" {
			want = "session s1   " + workers + " · opus · context 100%"
		}
		if status := m.statusText(); status != want {
			t.Errorf("%s: got %q, want %q", when, status, want)
		}
	}
	check("3 workers, 1 running", "workers 3 (1)",
		created("s1", ""), created("c1", "s1"), created("c2", "s1"), created("g1", "c1"), created("gone", "s1"),
		created("t1", ""), created("other", "t1"),
		started("c2"), ended("c2"), started("g1"), started("t1"), started("other"), archived("gone"))
	right := workersIcon + " 3 (1) · opus · " + battery100 + " 100%"
	left := idIcon + " s1"
	if line, want := ansi.Strip(m.statusLine(80)), left+strings.Repeat(" ", 80-ansi.StringWidth(left)-ansi.StringWidth(right))+right; line != want {
		t.Errorf("the drawn bar: got %q, want %q", line, want)
	}
	check("after the grandchild's turn ended", "workers 3", ended("g1"))
	check("with messages queued", "workers 3 (1)", queued("c1", "m1"), queued("c1", "m2"))
	check("with a message still queued after a turn", "workers 3 (1)", started("c1", "m1"), ended("c1"))
	check("once every queued message was taken", "workers 3", started("c1", "m2"), ended("c1"))
	check("several running descendants", "workers 3 (3)", started("c1"), started("c2"), started("g1"))
	check("killed and archived workers", "workers 2", ended("g1"), killedSession("c1"), archived("c2"))
	check("with every worker archived", "", archived("c1"), archived("g1"))
}

func TestANarrowStatusBarDropsTheIDThenTheWorkerCountThenTheModelThenTheContext(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.session.Model = "claude-opus-4-7"
	m.session.SessionID = sessionUUID
	m.lifecycle(created(sessionUUID, ""), created("c1", sessionUUID), started("c1"))
	m.conn = ""
	gauge := battery100 + " 100%"
	stages := []string{workersIcon + " 1 (1) · claude-opus-4-7 · " + gauge, "claude-opus-4-7 · " + gauge, gauge}
	for width := 80; width >= 0; width-- {
		want := ""
		for _, stage := range stages {
			if pad := width - ansi.StringWidth(stage); pad >= 0 {
				want = strings.Repeat(" ", pad) + stage
				break
			}
		}
		left := idIcon + " " + sessionUUID
		if pad := width - ansi.StringWidth(left) - ansi.StringWidth(stages[0]); pad >= groupGap {
			want = left + strings.Repeat(" ", pad) + stages[0]
		}
		if line := ansi.Strip(m.statusLine(width)); line != want {
			t.Errorf("at %d columns:\ngot  %q\nwant %q", width, line, want)
		}
	}
}

func TestTheStatusBarsPassingTextsStayLeftOfTheWorkerCount(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.lifecycle(created("s1", ""), created("c1", "s1"))
	m.conn = "offline"
	if status, want := m.statusText(), "session s1 · offline   workers 1 · opus · context 100%"; status != want {
		t.Errorf("got  %q\nwant %q", status, want)
	}
}

func TestTheCountsStartFromTheSessionListAndFollowTheEventsAfterIt(t *testing.T) {
	row := func(id, parent, status string, waiting int) api.ListedSession {
		return api.ListedSession{SessionID: id, SpawnedBy: parent, Status: status, Archived: status == "archived", Waiting: waiting, Position: 42}
	}
	release := make(chan struct{})
	since := make(chan int64, 1)
	event := func(position int64, kind, data string) client.Event {
		return client.Event{Event: api.Event{Position: position, Type: kind + ".v1", Data: jsontext.Value(data)}}
	}
	f := &fakeAPI{
		listed: []api.ListedSession{
			row("s1", "none", "idle", 0), row("c1", "s1", "running", 0), row("c2", "s1", "idle", 1), row("gone", "s1", "archived", 0),
			row("t1", "none", "killed", 2), row("t2", "none", "running", 0), row("t3", "none", "idle", 0),
		},
		lifecycle: func(position int64, onEvent func(client.Event) error) {
			since <- position
			<-release
			onEvent(event(43, "session-created", `{"sessionId":"c3","spawnedBy":"s1"}`))
			onEvent(event(44, "turn-started", `{"sessionId":"c2","turnId":"u1","messageIds":["m1"]}`))
			onEvent(event(45, "turn-ended", `{"sessionId":"c2","turnId":"u1"}`))
			onEvent(event(46, "message-received", `{"sessionId":"t3","messageId":"m2"}`))
		},
	}
	m := testModel(t, f)
	m.conn = ""
	go m.followSessions()
	m.Update(m.nextChanges())
	if status := m.statusText(); status != "session s1   workers 2 (2) · opus · context 100%" {
		t.Errorf("from the list alone: %q", status)
	}
	if got := <-since; got != 42 {
		t.Errorf("the lifecycle events are followed after position %d, want 42", got)
	}
	close(release)
	for range 4 {
		if strings.HasPrefix(m.statusText(), "session s1   workers 3 (1) · ") {
			return
		}
		m.Update(m.nextChanges())
	}
	if status := m.statusText(); !strings.HasPrefix(status, "session s1   workers 3 (1) · ") {
		t.Errorf("after the events that followed the list: %q", status)
	}
}
