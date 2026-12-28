package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	client "github.com/david/hark/hark-client"
)

// feed is the session's stream.
type feed struct {
	ctx    context.Context
	stream chan streamMsg
}

type streamMsg struct {
	events []client.Event
	state  client.State
	// caughtUp is whether the events that the server already had are over with these.
	caughtUp bool
	ended    bool
	err      error
}

const batchLimit = 1000

func newFeed(ctx context.Context) *feed {
	return &feed{ctx: ctx, stream: make(chan streamMsg, 64)}
}

func (m *model) follow() tea.Cmd {
	if m.isNew() {
		return nil
	}
	// A server from before forks ignores history, and has none to show.
	f, a, path := m.feed, m.api, "/sessions/"+m.session.SessionID+"/events?history=1"
	return func() tea.Msg {
		go f.run(a, path)
		return f.next()
	}
}

func (f *feed) run(a serverAPI, path string) {
	send := func(msg streamMsg) error {
		select {
		case f.stream <- msg:
			return nil
		case <-f.ctx.Done():
			return f.ctx.Err()
		}
	}
	err := a.Follow(f.ctx, path, 0, func(e client.Event) error {
		return send(streamMsg{events: []client.Event{e}})
	}, func(state client.State, err error) {
		if state == client.CaughtUp {
			send(streamMsg{caughtUp: true})
			return
		}
		send(streamMsg{state: state, err: err})
	})
	if f.ctx.Err() == nil {
		send(streamMsg{ended: true, err: err})
	}
}

// Taking whatever else is already waiting lets a long history replay in a few updates.
func (f *feed) next() tea.Msg {
	var msg streamMsg
	select {
	case msg = <-f.stream:
	case <-f.ctx.Done():
		return nil
	}
	for !msg.ended && !msg.caughtUp && len(msg.events) < batchLimit {
		select {
		case more := <-f.stream:
			msg.events = append(msg.events, more.events...)
			msg.caughtUp = more.caughtUp
			if more.state != 0 || more.ended {
				msg.state, msg.ended, msg.err = more.state, more.ended, more.err
			}
		default:
			return msg
		}
	}
	return msg
}
