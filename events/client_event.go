package events

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"hark/core"
)

// ClientEvent is a fact a client records about a session, such as a policy's. Its type is the client's own, and the
// server stores its payload without interpreting it, so it never goes in the Registry.
type ClientEvent struct {
	Name      ClientEventName `json:"-"`
	SessionID SessionID       `json:"sessionId"`
	Payload   ClientPayload   `json:"payload"`
}

func (e ClientEvent) Type() string {
	return e.Name.String()
}

func (e ClientEvent) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}

// ClientPrefix starts every client event's type, and no built-in one's, so the two can never clash.
const ClientPrefix = "client:"

const maxClientName = 63

var clientNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

type ClientEventName struct {
	value string
}

func IsClientType(raw string) bool {
	return strings.HasPrefix(raw, ClientPrefix)
}

func ParseClientEventName(raw string) (ClientEventName, error) {
	name, ok := strings.CutPrefix(raw, ClientPrefix)
	if !ok || len(name) > maxClientName || !clientNamePattern.MatchString(name) {
		return ClientEventName{}, fmt.Errorf("invalid client event type %q: want %sNAME, NAME 1-%d characters of kebab-case (a-z, 0-9 and single '-', starting with a letter)", raw, ClientPrefix, maxClientName)
	}
	return ClientEventName{raw}, nil
}

func (n ClientEventName) String() string {
	return n.value
}

// MaxClientPayload is the most bytes a client event's payload may hold, without its whitespace.
const MaxClientPayload = 64 << 10

var ErrPayloadNotJSON = errors.New("a payload must be JSON: UTF-8, with no duplicate names")

type ClientPayload struct {
	value jsontext.Value
}

func ParseClientPayload(raw []byte) (ClientPayload, error) {
	value := jsontext.Value(raw).Clone()
	if !value.IsValid() || value.Compact() != nil {
		return ClientPayload{}, ErrPayloadNotJSON
	}
	if value.Kind() != '{' {
		return ClientPayload{}, errors.New("a payload must be a JSON object")
	}
	if len(value) > MaxClientPayload {
		return ClientPayload{}, fmt.Errorf("a payload is at most %d bytes without whitespace, got %d", MaxClientPayload, len(value))
	}
	return ClientPayload{value}, nil
}

func (p ClientPayload) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteValue(p.value)
}

func (p *ClientPayload) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	*p, err = ParseClientPayload(raw)
	return err
}
