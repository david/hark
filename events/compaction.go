package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"hark/core"
)

type CompactionTrigger struct {
	value string
}

var (
	CompactedAuto   = CompactionTrigger{"auto"}
	CompactedManual = CompactionTrigger{"manual"}
)

func ParseCompactionTrigger(raw string) (CompactionTrigger, error) {
	for _, trigger := range []CompactionTrigger{CompactedAuto, CompactedManual} {
		if trigger.value == raw {
			return trigger, nil
		}
	}
	return CompactionTrigger{}, fmt.Errorf("invalid compaction trigger %q: want auto or manual", raw)
}

func (t CompactionTrigger) String() string {
	return t.value
}

func (t CompactionTrigger) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *CompactionTrigger) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseCompactionTrigger(string(raw))
	return err
}

// CompactionTurn is the turn the runtime compacted its own context in, or none for a compaction on a fork.
type CompactionTurn struct {
	none bool
	turn TurnID
}

func NoCompactionTurn() CompactionTurn {
	return CompactionTurn{none: true}
}

func CompactedInTurn(turn TurnID) CompactionTurn {
	return CompactionTurn{turn: turn}
}

func (t CompactionTurn) MarshalText() ([]byte, error) {
	if t.none {
		return []byte("none"), nil
	}
	return t.turn.MarshalText()
}

func (t *CompactionTurn) UnmarshalText(raw []byte) error {
	if string(raw) == "none" {
		*t = NoCompactionTurn()
		return nil
	}
	turn, err := ParseTurnID(string(raw))
	*t = CompactedInTurn(turn)
	return err
}

// Fork is a compacted fork of a session's runtime session: its ID, what compacting it used and cost, and the runtime's
// running cost total when it was done, which the first turn on it counts its own from.
type Fork struct {
	RuntimeSessionID RuntimeSessionID `json:"runtimeSessionId"`
	Usage            Usage            `json:"usage"`
	CostUSD          CostUSD          `json:"costUsd"`
	RuntimeCostUSD   RuntimeCost      `json:"runtimeCostUsd"`
}

// CompactionFork is the fork a compaction made, or none when the runtime compacted its own context in a turn.
type CompactionFork struct {
	none bool
	fork Fork
}

func NoCompactionFork() CompactionFork {
	return CompactionFork{none: true}
}

func CompactedInFork(fork Fork) CompactionFork {
	return CompactionFork{fork: fork}
}

func (f CompactionFork) Fork() (Fork, bool) {
	return f.fork, !f.none
}

func (f CompactionFork) MarshalJSONTo(enc *jsontext.Encoder) error {
	if f.none {
		return enc.WriteToken(jsontext.String("none"))
	}
	data, err := core.Encode(f.fork)
	if err != nil {
		return err
	}
	return enc.WriteValue(data)
}

func (f *CompactionFork) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "none" {
			return errors.New(`a compaction's fork is "none" or an object`)
		}
		*f = NoCompactionFork()
		return nil
	}
	var fork Fork
	if err := json.UnmarshalDecode(dec, &fork, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	if _, err := core.Encode(fork); err != nil {
		return err
	}
	*f = CompactedInFork(fork)
	return nil
}

// SessionCompacted has a turn or a fork, never both: the runtime compacted its context during a turn, or hark had a
// fork of the runtime session compacted beside the session's turns.
type SessionCompacted struct {
	SessionID SessionID         `json:"sessionId"`
	TurnID    CompactionTurn    `json:"turnId"`
	Trigger   CompactionTrigger `json:"trigger"`
	PreTokens Count             `json:"preTokens"`
	Fork      CompactionFork    `json:"fork"`
}

func (SessionCompacted) Type() string {
	return "session-compacted.v1"
}

func (e SessionCompacted) Tags() []core.Tag {
	tags := []core.Tag{e.SessionID.Tag()}
	if !e.TurnID.none {
		tags = append(tags, e.TurnID.turn.Tag())
	}
	return tags
}

type CompactionRequested struct {
	SessionID SessionID `json:"sessionId"`
}

func (CompactionRequested) Type() string {
	return "compaction-requested.v1"
}

func (e CompactionRequested) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}

// CompactionStarted is the fork of the runtime session being made, which holds the session up to CoversTo.
type CompactionStarted struct {
	SessionID SessionID   `json:"sessionId"`
	CoversTo  LogPosition `json:"coversTo"`
}

func (CompactionStarted) Type() string {
	return "compaction-started.v1"
}

func (e CompactionStarted) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}

type CompactionError struct {
	value string
}

func ParseCompactionError(raw string) (CompactionError, error) {
	if strings.TrimSpace(raw) == "" {
		return CompactionError{}, errors.New("a compaction's error is blank")
	}
	return CompactionError{raw}, nil
}

func (e CompactionError) MarshalText() ([]byte, error) {
	return []byte(e.value), nil
}

func (e *CompactionError) UnmarshalText(raw []byte) (err error) {
	*e, err = ParseCompactionError(string(raw))
	return err
}

type CompactionFailed struct {
	SessionID SessionID       `json:"sessionId"`
	Error     CompactionError `json:"error"`
}

func (CompactionFailed) Type() string {
	return "compaction-failed.v1"
}

func (e CompactionFailed) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
