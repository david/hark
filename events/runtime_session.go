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
	StartedNew         = SessionStart{"new"}
	StartedCheckpoint  = SessionStart{"checkpoint"}
	StartedCompaction  = SessionStart{"compaction"}
	StartedReplacement = SessionStart{"replacement"}
	StartedCopy        = SessionStart{"copy"}
)

func ParseSessionStart(raw string) (SessionStart, error) {
	for _, start := range []SessionStart{StartedNew, StartedCheckpoint, StartedCompaction, StartedReplacement, StartedCopy} {
		if start.value == raw {
			return start, nil
		}
	}
	return SessionStart{}, fmt.Errorf("invalid session start %q: want new, checkpoint, compaction, replacement or copy", raw)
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

// CopySource is the runtime session that a turn copied to make the one it ran on, or none when it copied nothing. A
// runtime session that was handed over as a replacement was made before the turn that binds it.
type CopySource struct {
	none bool
	id   RuntimeSessionID
}

func NoCopy() CopySource {
	return CopySource{none: true}
}

func CopiedFrom(id RuntimeSessionID) CopySource {
	return CopySource{id: id}
}

func (c CopySource) RuntimeSession() (RuntimeSessionID, bool) {
	return c.id, !c.none
}

func (c CopySource) MarshalText() ([]byte, error) {
	if c.none {
		return []byte("none"), nil
	}
	return c.id.MarshalText()
}

func (c *CopySource) UnmarshalText(raw []byte) error {
	if string(raw) == "none" {
		*c = NoCopy()
		return nil
	}
	id, err := ParseRuntimeSessionID(string(raw))
	if err != nil {
		return err
	}
	*c = CopiedFrom(id)
	return nil
}

type RuntimeSessionBound struct {
	SessionID        SessionID        `json:"sessionId"`
	TurnID           TurnID           `json:"turnId"`
	RuntimeSessionID RuntimeSessionID `json:"runtimeSessionId"`
	Start            SessionStart     `json:"start"`
	CopyOf           CopySource       `json:"copyOf"`
}

func (RuntimeSessionBound) Type() string {
	return "runtime-session-bound.v1"
}

func (e RuntimeSessionBound) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag()}
}
