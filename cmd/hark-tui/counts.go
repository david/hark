package main

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"hark/client"
)

// lifecyclePath is every event that changes which sessions exist, are archived, or are running a turn or have messages
// queued for one, and the subscription's limits, which any session may report.
const lifecyclePath = "/events?type=session-created,message-received,turn-started,turn-ended,session-killed,session-archived,session-unarchived,rate-limit-observed"

// A change is one lifecycle event, without the rest of its data: a session-created event holds a whole system prompt,
// a message its text. The first change is the session list, which replaces the whole tally. One with limits changes no
// session.
type change struct {
	kind, id, parent string
	messages         []string
	listed           tally
	limits           limits
}

type tallied struct {
	parent                    string
	running, killed, archived bool
	queued                    int
}

// tally holds every session the server has, from its lifecycle events.
type tally map[string]*tallied

// A count is how many sessions there are, archived ones left out, and how many of them are active: running a turn, or
// with messages queued for the next one, as the server's loop counts them.
type count struct {
	total, active int
}

func lifecycle(e client.Event) (change, bool) {
	if e.Name() == "rate-limit-observed" {
		return change{limits: limitsOf(e)}, true
	}
	var data struct {
		SessionID  string   `json:"sessionId"`
		SpawnedBy  string   `json:"spawnedBy"`
		MessageID  string   `json:"messageId"`
		MessageIDs []string `json:"messageIds"`
	}
	if json.Unmarshal(e.Data, &data) != nil || data.SessionID == "" {
		return change{}, false
	}
	if data.SpawnedBy == "none" {
		data.SpawnedBy = ""
	}
	if data.MessageID != "" {
		data.MessageIDs = append(data.MessageIDs, data.MessageID)
	}
	return change{kind: e.Name(), id: data.SessionID, parent: data.SpawnedBy, messages: data.MessageIDs}, true
}

func (t tally) apply(c change) {
	s := t[c.id]
	if s == nil {
		s = &tallied{}
		t[c.id] = s
	}
	switch c.kind {
	case "session-created":
		s.parent = c.parent
	case "message-received":
		s.queued += len(c.messages)
	case "turn-started":
		s.running = true
		s.queued -= len(c.messages)
	case "turn-ended":
		s.running = false
	case "session-killed":
		s.running, s.killed = false, true
	case "session-archived":
		s.archived = true
	case "session-unarchived":
		s.archived = false
	}
}

func (s *tallied) active() bool {
	return (s.running || s.queued > 0) && !s.killed && !s.archived
}

func (s *tallied) add(c *count, active bool) {
	if s.archived {
		return
	}
	c.total++
	if active {
		c.active++
	}
}

// count counts root's descendants, children and theirs, as workers, each active by its own state, and the top-level
// sessions, each active when it or any of its descendants is.
func (t tally) count(root string) (workers, sessions count) {
	busy := map[*tallied]bool{}
	for _, s := range t {
		if !s.active() {
			continue
		}
		for s.parent != "" && t[s.parent] != nil {
			s = t[s.parent]
		}
		busy[s] = true
	}
	children := map[string][]string{}
	for id, s := range t {
		if s.parent == "" {
			s.add(&sessions, busy[s])
		} else {
			children[s.parent] = append(children[s.parent], id)
		}
	}
	for level := children[root]; len(level) > 0; {
		var next []string
		for _, id := range level {
			t[id].add(&workers, t[id].active())
			next = append(next, children[id]...)
		}
		level = next
	}
	return workers, sessions
}

type changesMsg struct {
	changes []change
}

// listed is the tally of the session list, and the position to follow lifecycle events from.
func listed(list []client.Listed) (tally, int64) {
	t := tally{}
	var position int64
	for _, l := range list {
		s := &tallied{
			running:  l.Status == "running",
			killed:   l.Status == "killed",
			archived: l.Archived,
			queued:   l.Waiting,
		}
		if l.SpawnedBy != "none" {
			s.parent = l.SpawnedBy
		}
		t[l.SessionID] = s
		position = max(position, l.Position)
	}
	return t, position
}

// followSessions feeds the counts and the limits: one session list, then the lifecycle events after it, so the counts appear once,
// already right, without replaying every session's history. They're decoration: a list that fails is tried again, a
// stream that fails leaves them as they were, and the conversation's own stream reports the connection.
func (m *model) followSessions() {
	var list []client.Listed
	for {
		var err error
		if list, err = m.api.Sessions(m.ctx); err == nil {
			break
		}
		select {
		case <-time.After(time.Second):
		case <-m.ctx.Done():
			return
		}
	}
	t, position := listed(list)
	select {
	case m.changes <- change{listed: t}:
	case <-m.ctx.Done():
		return
	}
	m.api.Follow(m.ctx, lifecyclePath, position, func(e client.Event) error {
		c, ok := lifecycle(e)
		if !ok {
			return nil
		}
		select {
		case m.changes <- c:
			return nil
		case <-m.ctx.Done():
			return m.ctx.Err()
		}
	}, func(client.State, error) {})
}

func (m *model) nextChanges() tea.Msg {
	var msg changesMsg
	select {
	case c := <-m.changes:
		msg.changes = append(msg.changes, c)
	case <-m.ctx.Done():
		return nil
	}
	for len(msg.changes) < batchLimit {
		select {
		case c := <-m.changes:
			msg.changes = append(msg.changes, c)
		default:
			return msg
		}
	}
	return msg
}

func (m *model) counted(msg changesMsg) tea.Cmd {
	cmds := []tea.Cmd{m.nextChanges}
	for _, c := range msg.changes {
		if c.limits != nil {
			cmds = append(cmds, m.observed(c.limits))
			continue
		}
		if c.listed != nil {
			m.tally = c.listed
			continue
		}
		m.tally.apply(c)
	}
	m.workers, m.sessions = m.tally.count(m.session.SessionID)
	return tea.Batch(append(cmds, m.dueStopped())...)
}
