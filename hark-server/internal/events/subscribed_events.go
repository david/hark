package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
)

type SubscribedEvents struct {
	subs []string
}

func DefaultSubscribedEvents() SubscribedEvents {
	return SubscribedEvents{[]string{"turn-ended"}}
}

func NewSubscribedEvents(subs []string) (SubscribedEvents, error) {
	if len(subs) == 0 {
		return SubscribedEvents{}, errors.New("a subscription needs at least one event")
	}
	for _, sub := range subs {
		if names := notifierNames(); !slices.Contains(names, sub) {
			return SubscribedEvents{}, fmt.Errorf("invalid event %q: want a comma-separated list of %s", sub, strings.Join(names, ", "))
		}
	}
	return SubscribedEvents{slices.Clone(subs)}, nil
}

func ParseSubscribedEvents(raw string) (SubscribedEvents, error) {
	return NewSubscribedEvents(strings.Split(raw, ","))
}

func (n SubscribedEvents) Equal(other SubscribedEvents) bool {
	return slices.Equal(n.subs, other.subs)
}

func (n SubscribedEvents) Matches(event core.StoredEvent) bool {
	name, _, _ := strings.Cut(event.Type, ".")
	for _, sub := range n.subs {
		kind, reason, filtered := strings.Cut(sub, ":")
		if kind != name {
			continue
		}
		if !filtered {
			return true
		}
		var ended struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(event.Data, &ended) == nil && ended.Reason == reason {
			return true
		}
	}
	return false
}

func (n SubscribedEvents) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, n.subs)
}

func (n *SubscribedEvents) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("events must be an array")
	}
	var subs []string
	if err := json.UnmarshalDecode(dec, &subs); err != nil {
		return err
	}
	subscribed, err := NewSubscribedEvents(subs)
	*n = subscribed
	return err
}
