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

// RunMoment is what a run waits for in its session.
type RunMoment struct {
	value string
}

var AfterTurnEnded = RunMoment{"turn-ended"}

func ParseRunMoment(raw string) (RunMoment, error) {
	if raw != AfterTurnEnded.value {
		return RunMoment{}, fmt.Errorf("invalid moment %q to run a command after: want %s", raw, AfterTurnEnded.value)
	}
	return AfterTurnEnded, nil
}

func (m RunMoment) MarshalText() ([]byte, error) {
	return []byte(m.value), nil
}

func (m *RunMoment) UnmarshalText(raw []byte) (err error) {
	*m, err = ParseRunMoment(string(raw))
	return err
}

// Hold is whether the session's next turn waits for a run; the set flag keeps its Go zero value invalid.
type Hold struct {
	set, value bool
}

func NewHold(value bool) Hold {
	return Hold{true, value}
}

func (h Hold) Bool() bool {
	return h.value
}

func (h Hold) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Bool(h.value))
}

func (h *Hold) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if kind := dec.PeekKind(); kind != 't' && kind != 'f' {
		return errors.New("want true or false")
	}
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	*h = NewHold(token.Bool())
	return nil
}

// RunCommand is a program and its arguments, which may be empty.
type RunCommand struct {
	words []string
}

func NewRunCommand(words []string) (RunCommand, error) {
	if len(words) == 0 || strings.TrimSpace(words[0]) == "" {
		return RunCommand{}, errors.New("the command to run is blank")
	}
	for _, word := range words {
		if strings.ContainsRune(word, 0) {
			return RunCommand{}, fmt.Errorf("the command's argument %q contains a NUL byte", word)
		}
	}
	return RunCommand{slices.Clone(words)}, nil
}

func (c RunCommand) Words() []string {
	return slices.Clone(c.words)
}

func (c RunCommand) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, c.words)
}

func (c *RunCommand) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("a command to run must be an array")
	}
	var words []string
	if err := json.UnmarshalDecode(dec, &words); err != nil {
		return err
	}
	command, err := NewRunCommand(words)
	*c = command
	return err
}

// RunRequested is a command that waits for its session. Its actor asked for it, and the command acts as that actor.
type RunRequested struct {
	SessionID    SessionID  `json:"sessionId"`
	RunID        RunID      `json:"runId"`
	After        RunMoment  `json:"after"`
	HoldNextTurn Hold       `json:"holdNextTurn"`
	Command      RunCommand `json:"command"`
	Cwd          Dir        `json:"cwd"`
}

func (RunRequested) Type() string {
	return "run-requested.v1"
}

func (e RunRequested) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.RunID.Tag()}
}

type RunStarted struct {
	SessionID SessionID `json:"sessionId"`
	RunID     RunID     `json:"runId"`
}

func (RunStarted) Type() string {
	return "run-started.v1"
}

func (e RunStarted) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.RunID.Tag()}
}

// RunExit is the exit code of a run's command, or none when hark stopped it or never started it.
type RunExit struct {
	none bool
	code ExitCode
}

func NoRunExit() RunExit {
	return RunExit{none: true}
}

func RunExited(code ExitCode) RunExit {
	return RunExit{code: code}
}

func (e RunExit) MarshalJSONTo(enc *jsontext.Encoder) error {
	if e.none {
		return enc.WriteToken(jsontext.String("none"))
	}
	return e.code.MarshalJSONTo(enc)
}

func (e *RunExit) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "none" {
			return errors.New(`a run's exit code is a number or "none"`)
		}
		*e = NoRunExit()
		return nil
	}
	var code ExitCode
	err := code.UnmarshalJSONFrom(dec)
	*e = RunExited(code)
	return err
}

// RunError is why hark stopped a run's command or never started it, or none when the command exited by itself.
type RunError struct {
	value string
}

func NoRunError() RunError {
	return RunError{"none"}
}

func NewRunError(reason string) (RunError, error) {
	if strings.TrimSpace(reason) == "" || reason == "none" {
		return RunError{}, fmt.Errorf("a run's error %q names no reason", reason)
	}
	return RunError{reason}, nil
}

func (e RunError) MarshalText() ([]byte, error) {
	return []byte(e.value), nil
}

func (e *RunError) UnmarshalText(raw []byte) (err error) {
	if string(raw) == "none" {
		*e = NoRunError()
		return nil
	}
	*e, err = NewRunError(string(raw))
	return err
}

// RunEnded has either the command's exit code or an error.
type RunEnded struct {
	SessionID SessionID `json:"sessionId"`
	RunID     RunID     `json:"runId"`
	ExitCode  RunExit   `json:"exitCode"`
	Error     RunError  `json:"error"`
	Stdout    Text      `json:"stdout"`
	Stderr    Text      `json:"stderr"`
}

func (RunEnded) Type() string {
	return "run-ended.v1"
}

func (e RunEnded) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.RunID.Tag()}
}
