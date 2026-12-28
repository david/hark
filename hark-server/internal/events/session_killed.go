package events

import "github.com/david/hark/hark-server/internal/core"

type SessionKilled struct {
	SessionID SessionID `json:"sessionId"`
}

func (SessionKilled) Type() string {
	return "session-killed.v1"
}

func (e SessionKilled) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
