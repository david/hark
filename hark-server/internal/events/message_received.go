package events

import "github.com/david/hark/hark-server/internal/core"

type MessageReceived struct {
	SessionID SessionID   `json:"sessionId"`
	MessageID MessageID   `json:"messageId"`
	From      Sender      `json:"from"`
	Text      MessageText `json:"text"`
	Images    ImageList   `json:"images"`
}

func (MessageReceived) Type() string {
	return "message-received.v1"
}

func (e MessageReceived) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.MessageID.Tag()}
}
