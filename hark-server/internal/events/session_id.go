package events

import (
	"uuid"

	"github.com/david/hark/hark-server/internal/core"
)

type SessionID struct {
	value uuid.UUID
}

func NewSessionID(id uuid.UUID) (SessionID, error) {
	id, err := newUUID("session", id)
	return SessionID{id}, err
}

func ParseSessionID(raw string) (SessionID, error) {
	id, err := parseUUID("session", raw)
	return SessionID{id}, err
}

func (id SessionID) Tag() core.Tag {
	return core.NewTag("session", id.value)
}

func (id SessionID) RoleTag(role string) core.Tag {
	return core.NewRoleTag(role, id.value)
}

func (id SessionID) Actor() core.Actor {
	return core.SessionActor(id.value)
}

func (id SessionID) String() string {
	return id.value.String()
}

func (id SessionID) MarshalText() ([]byte, error) {
	return id.value.MarshalText()
}

func (id *SessionID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseSessionID(string(raw))
	return err
}
