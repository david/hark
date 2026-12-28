package events

import "github.com/david/hark/hark-server/internal/core"

type SessionUnarchived struct {
	SessionID SessionID `json:"sessionId"`
}

func (SessionUnarchived) Type() string {
	return "session-unarchived.v1"
}

func (e SessionUnarchived) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
