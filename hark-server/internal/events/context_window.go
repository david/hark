package events

import (
	"encoding/json/jsontext"
	"fmt"

	"github.com/david/hark/hark-server/internal/core"
)

// TokenLimit is a positive number of tokens, such as a model's context window.
type TokenLimit struct {
	value int64
}

func NewTokenLimit(value int64) (TokenLimit, error) {
	if value <= 0 {
		return TokenLimit{}, fmt.Errorf("token limit %d is not positive", value)
	}
	return TokenLimit{value}, nil
}

func (l TokenLimit) Int() int64 {
	return l.value
}

func (l TokenLimit) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(l.value))
}

func (l *TokenLimit) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[int64](dec)
	if err != nil {
		return err
	}
	*l, err = NewTokenLimit(value)
	return err
}

type ContextWindowReported struct {
	SessionID     SessionID  `json:"sessionId"`
	TurnID        TurnID     `json:"turnId"`
	Model         ModelName  `json:"model"`
	ContextWindow TokenLimit `json:"contextWindow"`
}

func (ContextWindowReported) Type() string {
	return "context-window-reported.v1"
}

func (e ContextWindowReported) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag()}
}
