package events

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"hark/core"
)

type RuntimeSessionID struct {
	value string
}

func ParseRuntimeSessionID(raw string) (RuntimeSessionID, error) {
	if raw == "" || raw == "none" || len(raw) > 256 || strings.ContainsFunc(raw, unicode.IsSpace) {
		return RuntimeSessionID{}, errors.New(`a runtime session ID is 1-256 characters without whitespace, and not "none"`)
	}
	return RuntimeSessionID{raw}, nil
}

func (id RuntimeSessionID) String() string {
	return id.value
}

func (id RuntimeSessionID) MarshalText() ([]byte, error) {
	return []byte(id.value), nil
}

func (id *RuntimeSessionID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseRuntimeSessionID(string(raw))
	return err
}

type SessionStart struct {
	value string
}

var (
	StartedNew        = SessionStart{"new"}
	StartedCheckpoint = SessionStart{"checkpoint"}
	StartedCompaction = SessionStart{"compaction"}
)

func ParseSessionStart(raw string) (SessionStart, error) {
	for _, start := range []SessionStart{StartedNew, StartedCheckpoint, StartedCompaction} {
		if start.value == raw {
			return start, nil
		}
	}
	return SessionStart{}, fmt.Errorf("invalid session start %q: want new, checkpoint or compaction", raw)
}

func (s SessionStart) String() string {
	return s.value
}

func (s SessionStart) MarshalText() ([]byte, error) {
	return []byte(s.value), nil
}

func (s *SessionStart) UnmarshalText(raw []byte) (err error) {
	*s, err = ParseSessionStart(string(raw))
	return err
}

type RuntimeSessionBound struct {
	SessionID        SessionID        `json:"sessionId"`
	TurnID           TurnID           `json:"turnId"`
	RuntimeSessionID RuntimeSessionID `json:"runtimeSessionId"`
	Start            SessionStart     `json:"start"`
}

func (RuntimeSessionBound) Type() string {
	return "runtime-session-bound.v1"
}

func (e RuntimeSessionBound) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag()}
}
