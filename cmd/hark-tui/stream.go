package main

import (
	tea "charm.land/bubbletea/v2"

	"hark/client"
)

type streamMsg struct {
	events []client.Event
	state  client.State
	ended  bool
	err    error
}

const batchLimit = 1000

func (m *model) follow() {
	send := func(msg streamMsg) error {
		select {
		case m.stream <- msg:
			return nil
		case <-m.ctx.Done():
			return m.ctx.Err()
		}
	}
	// A server from before forks ignores history, and has none to show.
	err := m.api.Follow(m.ctx, "/sessions/"+m.session.SessionID+"/events?history=1", 0, func(e client.Event) error {
		return send(streamMsg{events: []client.Event{e}})
	}, func(state client.State, err error) {
		send(streamMsg{state: state, err: err})
	})
	if m.ctx.Err() != nil {
		return
	}
	select {
	case m.stream <- streamMsg{ended: true, err: err}:
	case <-m.ctx.Done():
	}
}

// Taking whatever else is already waiting lets a long history replay in a few updates.
func (m *model) next() tea.Msg {
	var msg streamMsg
	select {
	case msg = <-m.stream:
	case <-m.ctx.Done():
		return nil
	}
	for !msg.ended && len(msg.events) < batchLimit {
		select {
		case more := <-m.stream:
			msg.events = append(msg.events, more.events...)
			if more.state != 0 || more.ended {
				msg.state, msg.ended, msg.err = more.state, more.ended, more.err
			}
		default:
			return msg
		}
	}
	return msg
}
