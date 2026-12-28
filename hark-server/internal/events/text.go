package events

import (
	"encoding/json/jsontext"
	"errors"
	"strings"
	"unicode"
)

// Text is any text, empty included; the set flag keeps its Go zero value invalid.
type Text struct {
	set   bool
	value string
}

func NewText(value string) Text {
	return Text{true, value}
}

func (t Text) String() string {
	return t.value
}

func (t Text) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.String(t.value))
}

func (t *Text) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '"' {
		return errors.New("text must be a string")
	}
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	*t = NewText(token.String())
	return nil
}

type Script struct {
	value string
}

func ParseScript(raw string) (Script, error) {
	if strings.TrimSpace(raw) == "" {
		return Script{}, errors.New("the script is blank")
	}
	return Script{raw}, nil
}

func (s Script) String() string {
	return s.value
}

func (s Script) MarshalText() ([]byte, error) {
	return []byte(s.value), nil
}

func (s *Script) UnmarshalText(raw []byte) (err error) {
	*s, err = ParseScript(string(raw))
	return err
}

type RuntimeMessageID struct {
	value string
}

func ParseRuntimeMessageID(raw string) (RuntimeMessageID, error) {
	if raw == "" || len(raw) > 256 || strings.ContainsFunc(raw, unicode.IsSpace) {
		return RuntimeMessageID{}, errors.New("a runtime message ID is 1-256 characters without whitespace")
	}
	return RuntimeMessageID{raw}, nil
}

func (id RuntimeMessageID) String() string {
	return id.value
}

func (id RuntimeMessageID) MarshalText() ([]byte, error) {
	return []byte(id.value), nil
}

func (id *RuntimeMessageID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseRuntimeMessageID(string(raw))
	return err
}

// TextPiece is a non-empty part of a streamed text; whitespace alone is a valid piece.
type TextPiece struct {
	value string
}

func ParseTextPiece(raw string) (TextPiece, error) {
	if raw == "" {
		return TextPiece{}, errors.New("a text piece is empty")
	}
	return TextPiece{raw}, nil
}

func (t TextPiece) String() string {
	return t.value
}

func (t TextPiece) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *TextPiece) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseTextPiece(string(raw))
	return err
}
