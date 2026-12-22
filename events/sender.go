package events

import (
	"fmt"
	"strings"

	"hark/core"
)

type Sender struct {
	value string
}

// "system" sends what hark itself tells a session, such as a changed file it loaded.
func ParseSender(raw string) (Sender, error) {
	if raw == "user" || raw == "system" {
		return Sender{raw}, nil
	}
	id, ok := strings.CutPrefix(raw, "session:")
	if !ok {
		return Sender{}, fmt.Errorf("invalid sender %q: want \"user\", \"system\" or \"session:<id>\"", raw)
	}
	if _, err := ParseSessionID(id); err != nil {
		return Sender{}, fmt.Errorf("invalid sender %q: %w", raw, err)
	}
	return Sender{raw}, nil
}

func SenderOf(actor core.Actor) (Sender, error) {
	return ParseSender(actor.String())
}

func (s Sender) String() string {
	return s.value
}

func (s Sender) MarshalText() ([]byte, error) {
	return []byte(s.value), nil
}

func (s *Sender) UnmarshalText(raw []byte) (err error) {
	*s, err = ParseSender(string(raw))
	return err
}
