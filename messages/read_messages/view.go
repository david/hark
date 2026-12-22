package read_messages

import (
	"context"
	"fmt"
	"strings"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

type Message struct {
	MessageID  events.MessageID `json:"messageId,omitzero"`
	Role       string           `json:"role"`
	From       events.Sender    `json:"from,omitzero"`
	Text       string           `json:"text"`
	Images     []events.Image   `json:"images,omitempty"`
	StopReason string           `json:"stopReason,omitzero"`
	RecordedAt string           `json:"recordedAt"`
}

type ErrNoReply struct {
	SessionID events.SessionID
}

func (e ErrNoReply) Error() string {
	return fmt.Sprintf("session %s has no reply yet", e.SessionID)
}

type session struct {
	exists   bool
	messages []Message
	replies  map[events.MessageID]int
	failure  *Message
}

func Read(ctx context.Context, store *core.EventStore, id events.SessionID) ([]Message, error) {
	s, err := load(ctx, store, id)
	return s.messages, err
}

func load(ctx context.Context, store *core.EventStore, id events.SessionID) (session, error) {
	var s session
	err := core.Load(ctx, store, core.NewFact(&s, []core.Tag{id.Tag()},
		core.On(func(s session, _ events.SessionCreated) session { s.exists = true; return s }),
		core.OnRecorded(func(s session, e events.MessageReceived, recordedAt string) session {
			s.messages = append(s.messages, Message{MessageID: e.MessageID, Role: "user", From: e.From, Text: e.Text.String(), Images: e.Images.Images(), RecordedAt: recordedAt})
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
			s.messages = append(s.messages, Message{MessageID: e.MessageID, Role: "assistant", Text: e.Text.String(), StopReason: events.NoStopReason().String(), RecordedAt: recordedAt})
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
				s.failure = &Message{Role: "error", Text: strings.Join(e.Errors.Errors(), "\n"), RecordedAt: recordedAt}
				s.messages = append(s.messages, *s.failure)
			}
			return s
		}),
	))
	switch {
	case err != nil:
		return session{}, err
	case !s.exists:
		return session{}, sessions.ErrNotFound{SessionID: id}
	case s.messages == nil:
		s.messages = []Message{}
	}
	return s, nil
}

func Last(ctx context.Context, store *core.EventStore, id events.SessionID) (Message, error) {
	s, err := load(ctx, store, id)
	if err != nil {
		return Message{}, err
	}
	if s.failure != nil {
		return *s.failure, nil
	}
	for i := len(s.messages) - 1; i >= 0; i-- {
		if s.messages[i].Role == "assistant" {
			return s.messages[i], nil
		}
	}
	return Message{}, ErrNoReply{id}
}
