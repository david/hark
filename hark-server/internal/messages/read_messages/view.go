package read_messages

import (
	"context"
	"fmt"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

// Message is one of the session's messages. InheritedFrom is the session it was in, for one that a fork has from
// before it was forked.
type Message struct {
	MessageID     events.MessageID `json:"messageId,omitzero"`
	InheritedFrom events.SessionID `json:"inheritedFrom,omitzero"`
	Role          string           `json:"role"`
	From          events.Sender    `json:"from,omitzero"`
	Text          string           `json:"text"`
	Images        []events.Image   `json:"images,omitempty"`
	StopReason    string           `json:"stopReason,omitzero"`
	RecordedAt    string           `json:"recordedAt"`
}

type ErrNoReply struct {
	SessionID events.SessionID
}

func (e ErrNoReply) Error() string {
	return fmt.Sprintf("session %s has no reply yet", e.SessionID)
}

type session struct {
	messages []Message
	replies  map[events.MessageID]int
	failure  *Message
}

func Read(ctx context.Context, store *core.EventStore, id events.SessionID) ([]Message, error) {
	s, err := load(ctx, store, id)
	return s.messages, err
}

func load(ctx context.Context, store *core.EventStore, id events.SessionID) (session, error) {
	history, err := sessions.HistoryOf(ctx, store, id)
	if err != nil {
		return session{}, err
	}
	inheritedFrom := func(in events.SessionID) events.SessionID {
		if in == id {
			return events.SessionID{}
		}
		return in
	}
	var s session
	err = history.Load(ctx, store, core.NewFact(&s, nil,
		core.OnRecorded(func(s session, e events.MessageReceived, recordedAt string) session {
			s.messages = append(s.messages, Message{MessageID: e.MessageID, InheritedFrom: inheritedFrom(e.SessionID), Role: "user", From: e.From, Text: e.Text.String(), Images: e.Images.Images(), RecordedAt: recordedAt})
			return s
		}),
		core.OnRecorded(func(s session, e events.AssistantTextAppended, recordedAt string) session {
			if i, ok := s.replies[e.MessageID]; ok {
				s.messages[i].Text += e.Text.String()
				return s
			}
			if s.replies == nil {
				s.replies = map[events.MessageID]int{}
			}
			s.replies[e.MessageID] = len(s.messages)
			s.messages = append(s.messages, Message{MessageID: e.MessageID, InheritedFrom: inheritedFrom(e.SessionID), Role: "assistant", Text: e.Text.String(), StopReason: events.NoStopReason().String(), RecordedAt: recordedAt})
			return s
		}),
		core.On(func(s session, e events.AssistantMessageCompleted) session {
			if i, ok := s.replies[e.MessageID]; ok {
				s.messages[i].StopReason = e.StopReason.String()
			}
			return s
		}),
		core.On(func(s session, _ events.TurnStarted) session { s.failure = nil; return s }),
		core.OnRecorded(func(s session, e events.TurnEnded, recordedAt string) session {
			if e.Reason == events.TurnFailed {
				failure := Message{InheritedFrom: inheritedFrom(e.SessionID), Role: "error", Text: strings.Join(e.Errors.Errors(), "\n"), RecordedAt: recordedAt}
				s.messages = append(s.messages, failure)
				if e.SessionID == id {
					s.failure = &failure
				}
			}
			return s
		}),
	))
	switch {
	case err != nil:
		return session{}, err
	case s.messages == nil:
		s.messages = []Message{}
	}
	return s, nil
}

// Last is the session's own last reply or failure, never one it inherited: that answered somebody else's question.
func Last(ctx context.Context, store *core.EventStore, id events.SessionID) (Message, error) {
	s, err := load(ctx, store, id)
	if err != nil {
		return Message{}, err
	}
	if s.failure != nil {
		return *s.failure, nil
	}
	for i := len(s.messages) - 1; i >= 0; i-- {
		if m := s.messages[i]; m.Role == "assistant" && m.InheritedFrom == (events.SessionID{}) {
			return m, nil
		}
	}
	return Message{}, ErrNoReply{id}
}
