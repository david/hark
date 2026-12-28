package events

import (
	"uuid"

	"github.com/david/hark/hark-server/internal/core"
)

type TurnID struct {
	value uuid.UUID
}

func NewTurnID(id uuid.UUID) (TurnID, error) {
	id, err := newUUID("turn", id)
	return TurnID{id}, err
}

func ParseTurnID(raw string) (TurnID, error) {
	id, err := parseUUID("turn", raw)
	return TurnID{id}, err
}

func (id TurnID) Tag() core.Tag {
	return core.NewTag("turn", id.value)
}

func (id TurnID) String() string {
	return id.value.String()
}

func (id TurnID) MarshalText() ([]byte, error) {
	return id.value.MarshalText()
}

func (id *TurnID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseTurnID(string(raw))
	return err
}
