package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
)

type Command struct {
	value string
}

func ParseCommand(raw string) (Command, error) {
	if strings.TrimSpace(raw) == "" {
		return Command{}, errors.New("the command is blank")
	}
	return Command{raw}, nil
}

func (c Command) String() string {
	return c.value
}

func (c Command) MarshalText() ([]byte, error) {
	return []byte(c.value), nil
}

func (c *Command) UnmarshalText(raw []byte) (err error) {
	*c, err = ParseCommand(string(raw))
	return err
}

type Description struct {
	value string
}

func ParseDescription(raw string) (Description, error) {
	if strings.TrimSpace(raw) == "" {
		return Description{}, errors.New("the description is blank")
	}
	return Description{raw}, nil
}

func (d Description) String() string {
	return d.value
}

func (d Description) MarshalText() ([]byte, error) {
	return []byte(d.value), nil
}

func (d *Description) UnmarshalText(raw []byte) (err error) {
	*d, err = ParseDescription(string(raw))
	return err
}

// Env may be empty; the set flag keeps its Go zero value invalid.
type Env struct {
	set  bool
	vars map[string]string
}

func NewEnv(vars map[string]string) (Env, error) {
	for name, value := range vars {
		if name == "" || strings.ContainsAny(name, "=\x00") || strings.ContainsRune(value, 0) {
			return Env{}, fmt.Errorf("invalid environment variable %q: a name is non-empty without '=' or NUL, and a value has no NUL", name)
		}
	}
	return Env{true, maps.Clone(vars)}, nil
}

func (e Env) Vars() map[string]string {
	return maps.Clone(e.vars)
}

func (e Env) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(e.vars)) {
		if err := enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.String(e.vars[name])); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

func (e *Env) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		return errors.New("env must be an object")
	}
	var vars map[string]string
	if err := json.UnmarshalDecode(dec, &vars); err != nil {
		return err
	}
	env, err := NewEnv(vars)
	*e = env
	return err
}

type ToolCallRequested struct {
	SessionID   SessionID   `json:"sessionId"`
	TurnID      TurnID      `json:"turnId"`
	ToolCallID  ToolCallID  `json:"toolCallId"`
	Command     Command     `json:"command"`
	Description Description `json:"description"`
	Env         Env         `json:"env"`
	Stdin       Text        `json:"stdin"`
}

func (ToolCallRequested) Type() string {
	return "tool-call-requested.v1"
}

func (e ToolCallRequested) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag(), e.ToolCallID.Tag()}
}

type ToolCallCompleted struct {
	SessionID  SessionID  `json:"sessionId"`
	TurnID     TurnID     `json:"turnId"`
	ToolCallID ToolCallID `json:"toolCallId"`
	ExitCode   ExitCode   `json:"exitCode"`
	Stdout     Text       `json:"stdout"`
	Stderr     Text       `json:"stderr"`
}

func (ToolCallCompleted) Type() string {
	return "tool-call-completed.v1"
}

func (e ToolCallCompleted) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag(), e.ToolCallID.Tag()}
}
