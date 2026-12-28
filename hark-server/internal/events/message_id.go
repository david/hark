package events

import (
	"uuid"

	"github.com/david/hark/hark-server/internal/core"
)

type MessageID struct {
	value uuid.UUID
}

func NewMessageID(id uuid.UUID) (MessageID, error) {
	id, err := newUUID("message", id)
	return MessageID{id}, err
}

func ParseMessageID(raw string) (MessageID, error) {
	id, err := parseUUID("message", raw)
	return MessageID{id}, err
}

func (id MessageID) Tag() core.Tag {
	return core.NewTag("message", id.value)
}

func (id MessageID) String() string {
	return id.value.String()
}

func (id MessageID) MarshalText() ([]byte, error) {
	return id.value.MarshalText()
}

func (id *MessageID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseMessageID(string(raw))
	return err
}
