package events

import (
	"uuid"

	"github.com/david/hark/hark-server/internal/core"
)

type ToolCallID struct {
	value uuid.UUID
}

func NewToolCallID(id uuid.UUID) (ToolCallID, error) {
	id, err := newUUID("tool call", id)
	return ToolCallID{id}, err
}

func ParseToolCallID(raw string) (ToolCallID, error) {
	id, err := parseUUID("tool call", raw)
	return ToolCallID{id}, err
}

func (id ToolCallID) Tag() core.Tag {
	return core.NewTag("toolCall", id.value)
}

func (id ToolCallID) String() string {
	return id.value.String()
}

func (id ToolCallID) MarshalText() ([]byte, error) {
	return id.value.MarshalText()
}

func (id *ToolCallID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseToolCallID(string(raw))
	return err
}
