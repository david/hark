package events

import "github.com/david/hark/hark-server/internal/core"

type Unsubscribed struct {
	SessionID  SessionID `json:"sessionId"`
	Subscriber SessionID `json:"subscriber"`
}

func (Unsubscribed) Type() string {
	return "unsubscribed.v1"
}

func (e Unsubscribed) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.Subscriber.RoleTag("subscriber")}
}
