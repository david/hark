package events

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/david/hark/hark-server/internal/core"
)

// SessionTitled records a session's title. Its metadata tells who set it.
type SessionTitled struct {
	SessionID SessionID    `json:"sessionId"`
	Title     SessionTitle `json:"title"`
}

func (SessionTitled) Type() string {
	return "session-titled.v1"
}

func (e SessionTitled) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}

const maxTitle = 200

type SessionTitle struct {
	value string
}

func ParseSessionTitle(raw string) (SessionTitle, error) {
	switch {
	case strings.TrimSpace(raw) == "":
		return SessionTitle{}, errors.New("a title is blank")
	case !utf8.ValidString(raw):
		return SessionTitle{}, errors.New("a title is not UTF-8 text")
	case strings.ContainsFunc(raw, unicode.IsControl):
		return SessionTitle{}, errors.New("a title is one line, with no control characters")
	case utf8.RuneCountInString(raw) > maxTitle:
		return SessionTitle{}, fmt.Errorf("a title is at most %d characters", maxTitle)
	}
	return SessionTitle{raw}, nil
}

func (t SessionTitle) String() string {
	return t.value
}

func (t SessionTitle) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *SessionTitle) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseSessionTitle(string(raw))
	return err
}
