package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"hark/client"
)

// feed is one run of a session's stream.
type feed struct {
	ctx    context.Context
	cancel context.CancelFunc
	stream chan streamMsg
}

type streamMsg struct {
	feed   *feed
	events []client.Event
	state  client.State
	ended  bool
	err    error
}

const batchLimit = 1000

func newFeed(ctx context.Context) *feed {
	ctx, cancel := context.WithCancel(ctx)
	return &feed{ctx: ctx, cancel: cancel, stream: make(chan streamMsg, 64)}
}

// follow copies what the stream needs first: by the time it runs, the window may show another session.
func (m *model) follow() tea.Cmd {
	if m.isNew() {
		return nil
	}
	// A server from before forks ignores history, and has none to show.
	f, a, path, since := m.feed, m.api, "/sessions/"+m.session.SessionID+"/events?history=1", m.conv.Last()
	return func() tea.Msg {
		go f.run(a, path, since)
		return f.next()
	}
}

func (f *feed) run(a api, path string, since int64) {
	send := func(msg streamMsg) error {
		select {
		case f.stream <- msg:
			return nil
		case <-f.ctx.Done():
			return f.ctx.Err()
		}
	}
	err := a.Follow(f.ctx, path, since, func(e client.Event) error {
		return send(streamMsg{events: []client.Event{e}})
	}, func(state client.State, err error) {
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
	msg.feed = f
	for !msg.ended && len(msg.events) < batchLimit {
		select {
		case more := <-f.stream:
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
