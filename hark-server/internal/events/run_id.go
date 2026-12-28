package events

import (
	"uuid"

	"github.com/david/hark/hark-server/internal/core"
)

type RunID struct {
	value uuid.UUID
}

func NewRunID(id uuid.UUID) (RunID, error) {
	id, err := newUUID("run", id)
	return RunID{id}, err
}

func ParseRunID(raw string) (RunID, error) {
	id, err := parseUUID("run", raw)
	return RunID{id}, err
}

func (id RunID) Tag() core.Tag {
	return core.NewTag("run", id.value)
}

func (id RunID) String() string {
	return id.value.String()
}

func (id RunID) MarshalText() ([]byte, error) {
	return id.value.MarshalText()
}

func (id *RunID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseRunID(string(raw))
	return err
}
