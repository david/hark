package events

import "github.com/david/hark/hark-server/internal/core"

type Subscribed struct {
	SessionID  SessionID        `json:"sessionId"`
	Subscriber SessionID        `json:"subscriber"`
	Events     SubscribedEvents `json:"events"`
}

func (Subscribed) Type() string {
	return "subscribed.v1"
}

func (e Subscribed) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.Subscriber.RoleTag("subscriber")}
}
