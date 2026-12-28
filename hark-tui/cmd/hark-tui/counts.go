package main

import (
	"encoding/json/v2"
	"time"

	tea "charm.land/bubbletea/v2"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

// lifecyclePath is every event that changes which sessions exist, are archived, or are running a turn or have messages
// queued for one.
const lifecyclePath = "/events?type=" + api.EventSessionCreated + "," + api.EventMessageReceived + "," + api.EventTurnStarted + "," +
	api.EventTurnEnded + "," + api.EventSessionKilled + "," + api.EventSessionArchived + "," + api.EventSessionUnarchived

// A change is one lifecycle event, without the rest of its data: a session-created event holds a whole system prompt,
// a message its text. The first change is the session list, which replaces the whole tally.
type change struct {
	kind, id, parent string
	messages         []string
	listed           tally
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
	c := change{kind: e.Name()}
	var err error
	switch e.Name() {
	case api.EventSessionCreated:
		var data api.SessionCreated
		err = json.Unmarshal(e.Data, &data)
		c.id = data.SessionID
		if data.SpawnedBy != "none" {
			c.parent = data.SpawnedBy
		}
	case api.EventMessageReceived:
		var data api.MessageReceived
		err = json.Unmarshal(e.Data, &data)
		c.id, c.messages = data.SessionID, []string{data.MessageID}
	case api.EventTurnStarted:
		var data api.TurnStarted
		err = json.Unmarshal(e.Data, &data)
		c.id, c.messages = data.SessionID, data.MessageIDs
	default:
		var data api.OfSession
		err = json.Unmarshal(e.Data, &data)
		c.id = data.SessionID
	}
	return c, err == nil && c.id != ""
}

func (t tally) apply(c change) {
	s := t[c.id]
	if s == nil {
		s = &tallied{}
		t[c.id] = s
	}
	switch c.kind {
	case api.EventSessionCreated:
		s.parent = c.parent
	case api.EventMessageReceived:
		s.queued += len(c.messages)
	case api.EventTurnStarted:
		s.running = true
		s.queued -= len(c.messages)
	case api.EventTurnEnded:
		s.running = false
	case api.EventSessionKilled:
		s.running, s.killed = false, true
	case api.EventSessionArchived:
		s.archived = true
	case api.EventSessionUnarchived:
		s.archived = false
	}
}

func (s *tallied) active() bool {
	return (s.running || s.queued > 0) && !s.killed && !s.archived
}

func (s *tallied) add(c *count) {
	if s.archived {
		return
	}
	c.total++
	if s.active() {
		c.active++
	}
}

// count counts root's descendants, children and theirs, as workers, each active by its own state.
func (t tally) count(root string) (workers count) {
	children := map[string][]string{}
	for id, s := range t {
		if s.parent != "" {
			children[s.parent] = append(children[s.parent], id)
		}
	}
	for level := children[root]; len(level) > 0; {
		var next []string
		for _, id := range level {
			t[id].add(&workers)
			next = append(next, children[id]...)
		}
		level = next
	}
	return workers
}

type changesMsg struct {
	changes []change
}

// listed is the tally of the session list, and the position to follow lifecycle events from.
func listed(list []api.ListedSession) (tally, int64) {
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

// followSessions feeds the worker count: one session list, then the lifecycle events after it, so the count appears once,
// already right, without replaying every session's history. It's decoration: a list that fails is tried again, a
// stream that fails leaves it as it was, and the conversation's own stream reports the connection.
func (m *model) followSessions() {
	var list []api.ListedSession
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
	for _, c := range msg.changes {
		if c.listed != nil {
			m.tally = c.listed
			continue
		}
		m.tally.apply(c)
	}
	m.workers = m.tally.count(m.session.SessionID)
	return m.nextChanges
}
