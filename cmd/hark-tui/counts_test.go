package main

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"hark/client"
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

func TestTheStatusBarCountsTheSessionsWorkersAndTheTopLevelSessions(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	if status := m.statusText(); status != "connecting…   opus · context 100%" {
		t.Errorf("before any session is counted: %q", status)
	}
	m.lifecycle(
		created("s1", ""), created("c1", "s1"), created("c2", "s1"), created("g1", "c1"), created("gone", "s1"),
		created("t1", ""), created("t2", ""), created("t3", ""), created("t4", ""), created("old", ""), created("other", "t1"),
		started("c2"), ended("c2"), started("g1"), started("t1"), started("t2"), started("t3"), ended("t3"),
		started("other"), archived("gone"), archived("old"),
	)
	m.conn = ""
	if status := m.statusText(); status != "sessions 5 (3)   workers 3 (1) · opus · context 100%" {
		t.Errorf("3 workers, 1 running, and 5 sessions, 3 active: %q", status)
	}
	if line := ansi.Strip(m.statusLine(80)); !strings.HasPrefix(line, sessionsIcon+" 5 (3)   ") || !strings.HasSuffix(line, "   "+workersIcon+" 3 (1) · opus · "+battery100+" 100%") {
		t.Errorf("the drawn bar: %q", line)
	}
	m.holdNotice("copied")
	if status := m.statusText(); status != "sessions 5 (3) · copied   workers 3 (1) · opus · context 100%" {
		t.Errorf("with a notice: %q", status)
	}
	m.holdNotice("")
	m.lifecycle(ended("g1"))
	if status := m.statusText(); !strings.HasPrefix(status, "sessions 5 (2)   workers 3 · ") {
		t.Errorf("after the grandchild's turn ended: %q", status)
	}
	m.lifecycle(queued("c1", "m1"), queued("c1", "m2"), queued("t4", "m3"))
	if status := m.statusText(); !strings.HasPrefix(status, "sessions 5 (4)   workers 3 (1) · ") {
		t.Errorf("with messages queued: %q", status)
	}
	m.lifecycle(started("c1", "m1"), ended("c1"))
	if status := m.statusText(); !strings.HasPrefix(status, "sessions 5 (4)   workers 3 (1) · ") {
		t.Errorf("with a message still queued after a turn: %q", status)
	}
	m.lifecycle(started("c1", "m2"), ended("c1"), started("t4", "m3"), ended("t4"))
	if status := m.statusText(); !strings.HasPrefix(status, "sessions 5 (2)   workers 3 · ") {
		t.Errorf("once every queued message was taken: %q", status)
	}
	m.lifecycle(started("c1"), killedSession("c1"), queued("t2", "m4"), killedSession("t2"))
	if status := m.statusText(); !strings.HasPrefix(status, "sessions 5 (1)   workers 3 · ") {
		t.Errorf("killed sessions aren't active: %q", status)
	}
	m.lifecycle(archived("c1"), archived("g1"), archived("c2"), unarchived("old"))
	if status := m.statusText(); status != "sessions 6 (1)   opus · context 100%" {
		t.Errorf("with every worker archived: %q", status)
	}
}

func TestATopLevelSessionIsActiveWhenADescendantIs(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.conn = ""
	check := func(when, counts string, changes ...change) {
		t.Helper()
		m.lifecycle(changes...)
		if status := m.statusText(); status != counts+" · opus · context 100%" {
			t.Errorf("%s: %q, want the counts %q", when, status, counts)
		}
	}
	check("a running child", "sessions 2 (1)   workers 1 (1)",
		created("s1", ""), created("c1", "s1"), created("t1", ""), started("c1"))
	check("its turn ended", "sessions 2   workers 1", ended("c1"))
	check("only a grandchild running", "sessions 2 (1)   workers 2 (1)", created("g1", "c1"), started("g1"))
	check("several running descendants", "sessions 2 (1)   workers 3 (3)", created("c2", "s1"), started("c1"), started("c2"))
	check("killed and archived children", "sessions 2   workers 2",
		ended("g1"), killedSession("c1"), archived("c2"))
	check("another session's child running", "sessions 2 (1)   workers 2", created("o1", "t1"), started("o1"))
}

func TestANarrowStatusBarDropsTheSessionCountBeforeTheWorkerCount(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.lifecycle(created("s1", ""), created("c1", "s1"), started("c1"), created("t1", ""), started("t1"))
	m.conn = ""
	workers, sessions := workersIcon+" 1 (1)", sessionsIcon+" 2 (2)"
	const notice = "copied"
	tail := "opus · " + battery100 + " 100%"
	right := workers + " · " + tail
	left := sessions + " · " + notice
	gap := strings.Repeat(" ", groupGap)
	all := left + gap + right
	for _, c := range []struct {
		width int
		want  string
	}{
		{ansi.StringWidth(all), all},
		{ansi.StringWidth(all) - 1, notice + strings.Repeat(" ", ansi.StringWidth(sessions+" · ")-1) + gap + right},
		{ansi.StringWidth(notice+gap+right) - 1, notice + strings.Repeat(" ", ansi.StringWidth(workers+" · ")-1) + gap + tail},
		{ansi.StringWidth(notice + gap + tail), notice + gap + tail},
	} {
		m.holdNotice(notice)
		if line := ansi.Strip(m.statusLine(c.width)); line != c.want {
			t.Errorf("at %d columns:\ngot  %q\nwant %q", c.width, line, c.want)
		}
	}
}

func TestTheCountsStartFromTheSessionListAndFollowTheEventsAfterIt(t *testing.T) {
	row := func(id, parent, status string, waiting int) client.Listed {
		return client.Listed{SessionID: id, SpawnedBy: parent, Status: status, Archived: status == "archived", Waiting: waiting, Position: 42}
	}
	release := make(chan struct{})
	since := make(chan int64, 1)
	event := func(position int64, kind, data string) client.Event {
		return client.Event{Position: position, Type: kind + ".v1", Data: jsontext.Value(data)}
	}
	f := &fakeAPI{
		listed: []client.Listed{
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
	if status := m.statusText(); status != "sessions 4 (2)   workers 2 (2) · opus · context 100%" {
		t.Errorf("from the list alone: %q", status)
	}
	if got := <-since; got != 42 {
		t.Errorf("the lifecycle events are followed after position %d, want 42", got)
	}
	close(release)
	for range 4 {
		if strings.HasPrefix(m.statusText(), "sessions 4 (3)   workers 3 (1) · ") {
			return
		}
		m.Update(m.nextChanges())
	}
	if status := m.statusText(); !strings.HasPrefix(status, "sessions 4 (3)   workers 3 (1) · ") {
		t.Errorf("after the events that followed the list: %q", status)
	}
}
