package loop

import (
	"maps"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

type sentFrom struct {
	session events.SessionID
	window  core.WindowID
}

// SendFrom calls send, which records a message sent from a window, and remembers the window until a turn starts with
// the message, or its session is killed. Like the tokens, it lives only in this process.
func (m *Manager) SendFrom(window core.WindowID, session events.SessionID, message events.MessageID, send func() error) error {
	if window.IsNone() {
		return send()
	}
	// Before the message is recorded, as its turn may start at once.
	m.mu.Lock()
	m.windows[message] = sentFrom{session, window}
	m.mu.Unlock()
	err := send()
	if err != nil {
		m.mu.Lock()
		delete(m.windows, message)
		m.mu.Unlock()
	}
	return err
}

// takeWindow returns the window of the last of a turn's messages that has one.
func (m *Manager) takeWindow(messages []events.MessageReceived) core.WindowID {
	m.mu.Lock()
	defer m.mu.Unlock()
	var last core.WindowID
	for _, message := range messages {
		if from, ok := m.windows[message.MessageID]; ok {
			last = from.window
			delete(m.windows, message.MessageID)
		}
	}
	return last
}

// forgetWindows is for a killed session: its queued messages never start a turn. Those of an archived one still may.
// The caller holds m.mu.
func (m *Manager) forgetWindows(session events.SessionID) {
	maps.DeleteFunc(m.windows, func(_ events.MessageID, from sentFrom) bool { return from.session == session })
}
