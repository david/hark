package events

import (
	"errors"
	"strings"
)

type SystemPrompt struct {
	value string
}

func ParseSystemPrompt(raw string) (SystemPrompt, error) {
	if strings.TrimSpace(raw) == "" {
		return SystemPrompt{}, errors.New("system prompt is blank")
	}
	return SystemPrompt{raw}, nil
}

func (p SystemPrompt) String() string {
	return p.value
}

func (p SystemPrompt) MarshalText() ([]byte, error) {
	return []byte(p.value), nil
}

func (p *SystemPrompt) UnmarshalText(raw []byte) (err error) {
	*p, err = ParseSystemPrompt(string(raw))
	return err
}
