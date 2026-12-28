package events

import (
	"errors"
	"strings"
)

type MessageText struct {
	value string
}

func ParseMessageText(raw string) (MessageText, error) {
	if strings.TrimSpace(raw) == "" {
		return MessageText{}, errors.New("message text is blank")
	}
	return MessageText{raw}, nil
}

func (t MessageText) String() string {
	return t.value
}

func (t MessageText) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *MessageText) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseMessageText(string(raw))
	return err
}
