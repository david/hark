package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

type TurnEndReason struct {
	value string
}

var (
	TurnCompleted   = TurnEndReason{"completed"}
	TurnInterrupted = TurnEndReason{"interrupted"}
	TurnFailed      = TurnEndReason{"error"}
)

func ParseTurnEndReason(raw string) (TurnEndReason, error) {
	for _, reason := range []TurnEndReason{TurnCompleted, TurnInterrupted, TurnFailed} {
		if reason.value == raw {
			return reason, nil
		}
	}
	return TurnEndReason{}, fmt.Errorf("invalid turn end reason %q: want completed, interrupted or error", raw)
}

func (r TurnEndReason) String() string {
	return r.value
}

func (r TurnEndReason) MarshalText() ([]byte, error) {
	return []byte(r.value), nil
}

func (r *TurnEndReason) UnmarshalText(raw []byte) (err error) {
	*r, err = ParseTurnEndReason(string(raw))
	return err
}

type StopReason struct {
	value string
}

func NoStopReason() StopReason {
	return StopReason{"none"}
}

func ParseStopReason(raw string) (StopReason, error) {
	if raw == "" || len(raw) > 64 || strings.ContainsFunc(raw, unicode.IsSpace) {
		return StopReason{}, fmt.Errorf("invalid stop reason %q: want 1-64 characters without whitespace", raw)
	}
	return StopReason{raw}, nil
}

func (r StopReason) String() string {
	return r.value
}

func (r StopReason) MarshalText() ([]byte, error) {
	return []byte(r.value), nil
}

func (r *StopReason) UnmarshalText(raw []byte) (err error) {
	*r, err = ParseStopReason(string(raw))
	return err
}

// ErrorList may be empty; the set flag keeps its Go zero value invalid.
type ErrorList struct {
	set    bool
	errors []string
}

func NewErrorList(errs ...string) (ErrorList, error) {
	for _, err := range errs {
		if strings.TrimSpace(err) == "" {
			return ErrorList{}, errors.New("an error message is blank")
		}
	}
	return ErrorList{true, slices.Clone(errs)}, nil
}

func (l ErrorList) Errors() []string {
	return slices.Clone(l.errors)
}

func (l ErrorList) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, append([]string{}, l.errors...))
}

func (l *ErrorList) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("errors must be an array")
	}
	var errs []string
	if err := json.UnmarshalDecode(dec, &errs); err != nil {
		return err
	}
	list, err := NewErrorList(errs...)
	*l = list
	return err
}
