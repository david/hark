package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
)

type Notifier interface {
	core.Event
	Notice(by core.Actor) any
}

type turnEndedNotice struct {
	Type       string        `json:"type"`
	Reason     TurnEndReason `json:"reason"`
	Errors     ErrorList     `json:"errors"`
	DurationMs Count         `json:"durationMs"`
	Tokens     noticeTokens  `json:"tokens"`
}

func (e TurnEnded) Notice(core.Actor) any {
	return turnEndedNotice{e.Type(), e.Reason, e.Errors, e.DurationMs, noticeTokens{e.Usage}}
}

// noticeTokens are a turn's input tokens, without those read from the cache, and its output tokens, as hark tui counts
// them. The event holds zeros when the runtime reported no usage, which no answered request has, so they are "none".
type noticeTokens struct{ usage Usage }

func (t noticeTokens) MarshalJSONTo(enc *jsontext.Encoder) error {
	if t.usage == NoUsage() {
		return enc.WriteToken(jsontext.String("none"))
	}
	return json.MarshalEncode(enc, struct {
		In  int64 `json:"in"`
		Out int64 `json:"out"`
	}{t.usage.InputTokens.Int() + t.usage.CacheCreationTokens.Int(), t.usage.OutputTokens.Int()})
}

type byNotice struct {
	Type string     `json:"type"`
	By   core.Actor `json:"by"`
}

func (e SessionKilled) Notice(by core.Actor) any {
	return byNotice{e.Type(), by}
}

func (e SessionArchived) Notice(by core.Actor) any {
	return byNotice{e.Type(), by}
}

type notifier struct {
	event  Notifier
	decode func([]byte) (Notifier, error)
}

func notifierOf[E Notifier]() notifier {
	var e E
	return notifier{e, func(data []byte) (Notifier, error) { return core.Decode[E](data) }}
}

var notifiers = []notifier{notifierOf[TurnEnded](), notifierOf[SessionKilled](), notifierOf[SessionArchived]()}

func notifierNames() []string {
	var names []string
	for _, n := range notifiers {
		name, _, _ := strings.Cut(n.event.Type(), ".")
		names = append(names, name)
		if _, ok := n.event.(TurnEnded); ok {
			for _, reason := range []TurnEndReason{TurnCompleted, TurnInterrupted, TurnFailed} {
				names = append(names, name+":"+reason.String())
			}
		}
	}
	return names
}

// NoticeText is what a subscribed spawner receives for the event: its notice, not the whole event, to keep the
// spawner's context small.
func NoticeText(stored core.StoredEvent) (string, error) {
	for _, n := range notifiers {
		if n.event.Type() != stored.Type {
			continue
		}
		e, err := n.decode(stored.Data)
		if err != nil {
			return "", err
		}
		by, _, err := core.ParseMetadata(stored.Metadata)
		if err != nil {
			return "", err
		}
		text, err := json.Marshal(e.Notice(by))
		return string(text), err
	}
	return "", fmt.Errorf("%s has no notice", stored.Type)
}
