package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
	"hark/client/conversation"
)

// switchEvent is the client event that asks the window it is sent to to show another session.
const switchEvent = "client:tui-switch"

type switchPayload struct {
	SessionID string `json:"sessionId"`
}

type targetMsg struct {
	request int
	session client.Session
	err     error
}

// clipboardTextMsg is what the textarea's own command read from the clipboard.
type clipboardTextMsg struct{ msg tea.Msg }

// switchAsked looks up the session that a switch event names. One in the log is ignored: anyone can store an event of that
// type, and every window that replays the history would act on it.
func (m *model) switchAsked(e client.Event) (tea.Cmd, bool) {
	if e.Type != switchEvent || !e.Transient() {
		return nil, false
	}
	var data struct {
		Payload switchPayload `json:"payload"`
	}
	// The latest request counts, so one that waits for a draft is dropped even if this one fails.
	m.due = nil
	m.switches++
	if json.Unmarshal(e.Data, &data) != nil || data.Payload.SessionID == "" {
		return m.say("can't switch: the request names no session"), true
	}
	id, request := data.Payload.SessionID, m.switches
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		session, err := m.api.Session(ctx, id)
		return targetMsg{request, session, requestError(ctx, err)}
	}, true
}

func (m *model) targeted(msg targetMsg) tea.Cmd {
	switch {
	case msg.request != m.switches:
		return nil
	case msg.err != nil:
		return m.say("can't switch: " + msg.err.Error())
	}
	if err := cantShow(msg.session); err != nil {
		return m.say("can't switch: " + err.Error())
	}
	if msg.session.SessionID != m.session.SessionID {
		m.due = &msg.session
	}
	return nil
}

// cantShow says why a window can't switch to a session that has no agent left to switch it back, or returns nil.
func cantShow(s client.Session) error {
	switch conversation.Status(s.Status) {
	case conversation.Killed, conversation.Archived:
		return fmt.Errorf("session %s is %s, so its agent couldn't switch the window back; hark tui %s in another window shows it", s.SessionID, s.Status, s.SessionID)
	}
	return nil
}

// dueStopped drops a waiting switch whose session was killed or archived meanwhile.
func (m *model) dueStopped() tea.Cmd {
	if m.due == nil || m.tally[m.due.SessionID] == nil {
		return nil
	}
	target := *m.due
	switch t := m.tally[target.SessionID]; {
	case t.killed:
		target.Status = string(conversation.Killed)
	case t.archived:
		target.Status = string(conversation.Archived)
	default:
		return nil
	}
	m.due = nil
	return m.say("can't switch: " + cantShow(target).Error())
}

// drafting says whether the input holds something the user would send to the session shown, or is about to.
func (m *model) drafting() bool {
	return strings.TrimSpace(m.input.Value()) != "" || len(m.draft) > 0 || m.pasting > 0
}

// switchIfDue runs after every update, so a switch that waits for a draft happens as soon as the input is empty. The
// session that was shown is kept, with what wasn't sent to it and how far its events were seen. A notice newer than
// noticeID is of this same update, so it is carried over: nobody has seen it yet.
func (m *model) switchIfDue(noticeID int) tea.Cmd {
	if m.due == nil || m.drafting() || m.ctx.Err() != nil {
		return nil
	}
	session := *m.due
	m.due = nil
	unseen := ""
	if m.noticeID != noticeID {
		unseen = m.notice
	}
	m.input.Reset()
	m.left[m.session.SessionID] = m.attachment
	a := m.left[session.SessionID]
	if a == nil {
		a = newAttachment(session)
	} else {
		delete(m.left, session.SessionID)
		a.setSession(session)
	}
	cmd := m.attach(a)
	if unseen != "" {
		cmd = tea.Batch(cmd, m.say(unseen))
	}
	return cmd
}

const (
	longestName  = 40
	shortestName = 8
)

// unsentText names the sessions shown before that have a message that wasn't sent. Their titles are cut evenly to keep
// it within half the window, and those that then look the same, or have none, are told apart by the end of their IDs.
func (m *model) unsentText() string {
	var sessions []client.Session
	messages := 0
	for _, id := range slices.Sorted(maps.Keys(m.left)) {
		a := m.left[id]
		if a.failed() < 0 {
			continue
		}
		sessions = append(sessions, a.session)
		for _, p := range a.pending {
			if p.err != nil {
				messages++
			}
		}
	}
	if messages == 0 {
		return ""
	}
	text := "unsent message in "
	if messages > 1 {
		text = "unsent messages in "
	}
	for longest := longestName; ; longest-- {
		names := shortNames(sessions, longest)
		if longest == shortestName || ansi.StringWidth(text+names) <= m.width/2 {
			return text + names
		}
	}
}

func shortNames(sessions []client.Session, longest int) string {
	names := make([]string, len(sessions))
	same := map[string]int{}
	for i, s := range sessions {
		names[i] = "session"
		if s.Title != "" {
			names[i] = `"` + ansi.Truncate(printable(s.Title), longest, "…") + `"`
		}
		same[names[i]]++
	}
	for i, s := range sessions {
		if s.Title == "" || same[names[i]] > 1 {
			names[i] += " …" + s.SessionID[max(0, len(s.SessionID)-8):]
		}
	}
	return strings.Join(names, ", ")
}

func (m *model) dueText() string {
	if m.due == nil {
		return ""
	}
	name := "session " + m.due.SessionID
	if m.due.Title != "" {
		name = `"` + printable(m.due.Title) + `"`
	}
	return "switching to " + name + " once the input is empty"
}

// unsentElsewhere tells, when the window closes, of messages to sessions it no longer shows, as nothing on the screen did.
func (m *model) unsentElsewhere() []string {
	var lines []string
	for _, id := range slices.Sorted(maps.Keys(m.left)) {
		for _, p := range m.left[id].pending {
			switch {
			case p.err != nil:
				lines = append(lines, fmt.Sprintf("a message to session %s wasn't sent: %s", id, p.text))
			case p.messageID == "":
				lines = append(lines, fmt.Sprintf("a message to session %s may not have been sent: %s", id, p.text))
			}
		}
	}
	return lines
}

// pasteText lets the textarea read the clipboard. Its answer comes later, so a switch waits for it.
func (m *model) pasteText(key tea.KeyPressMsg) tea.Cmd {
	var read tea.Cmd
	m.input, read = m.input.Update(key)
	if read == nil {
		return nil
	}
	m.pasting++
	return func() tea.Msg { return clipboardTextMsg{read()} }
}
