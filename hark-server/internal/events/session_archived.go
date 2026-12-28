package events

import "github.com/david/hark/hark-server/internal/core"

type SessionArchived struct {
	SessionID SessionID `json:"sessionId"`
}

func (SessionArchived) Type() string {
	return "session-archived.v1"
}

func (e SessionArchived) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
