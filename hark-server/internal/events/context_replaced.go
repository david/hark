package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
)

// MaxReplacementBytes leaves room beside the text for the turns after it, which the model gets with it.
const MaxReplacementBytes = 300 << 10

type ReplacementText struct {
	value string
}

func ParseReplacementText(raw string) (ReplacementText, error) {
	if strings.TrimSpace(raw) == "" {
		return ReplacementText{}, errors.New("the text to replace the context with is blank")
	}
	if len(raw) > MaxReplacementBytes {
		return ReplacementText{}, fmt.Errorf("the text to replace the context with is %d bytes; at most %d (300 KB) fit", len(raw), MaxReplacementBytes)
	}
	return ReplacementText{raw}, nil
}

func (t ReplacementText) String() string {
	return t.value
}

func (t ReplacementText) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *ReplacementText) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseReplacementText(string(raw))
	return err
}

// ReplacementContent is what a context is replaced with: a text, or a runtime session that has the conversation in some
// other form, such as a compacted copy of the one the session was on.
type ReplacementContent struct {
	text           ReplacementText
	runtimeSession RuntimeSessionID
}

func ReplacedWithText(text ReplacementText) ReplacementContent {
	return ReplacementContent{text: text}
}

func ReplacedWithRuntimeSession(id RuntimeSessionID) ReplacementContent {
	return ReplacementContent{runtimeSession: id}
}

func (c ReplacementContent) Text() (ReplacementText, bool) {
	return c.text, c.text != ReplacementText{}
}

func (c ReplacementContent) RuntimeSession() (RuntimeSessionID, bool) {
	return c.runtimeSession, c.runtimeSession != RuntimeSessionID{}
}

type replacementContent struct {
	Text             ReplacementText  `json:"text,omitzero"`
	RuntimeSessionID RuntimeSessionID `json:"runtimeSessionId,omitzero"`
}

func (c ReplacementContent) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, replacementContent{c.text, c.runtimeSession})
}

func (c *ReplacementContent) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var raw replacementContent
	if err := json.UnmarshalDecode(dec, &raw, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	*c = ReplacementContent{raw.Text, raw.RuntimeSessionID}
	_, text := c.Text()
	if _, runtimeSession := c.RuntimeSession(); text == runtimeSession {
		return errors.New("a context is replaced with either a text or a runtimeSessionId")
	}
	return nil
}

// ReplacementUsage is what making a replacement used, or unknown when its maker didn't say.
type ReplacementUsage struct {
	unknown bool
	usage   Usage
}

func UnknownReplacementUsage() ReplacementUsage {
	return ReplacementUsage{unknown: true}
}

func (u ReplacementUsage) Value() (Usage, bool) {
	return u.usage, !u.unknown
}

func (u ReplacementUsage) MarshalJSONTo(enc *jsontext.Encoder) error {
	if u.unknown {
		return enc.WriteToken(jsontext.String("unknown"))
	}
	data, err := core.Encode(u.usage)
	if err != nil {
		return err
	}
	return enc.WriteValue(data)
}

func (u *ReplacementUsage) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		*u = UnknownReplacementUsage()
		return readUnknown(dec)
	}
	var usage Usage
	err := usage.UnmarshalJSONFrom(dec)
	*u = ReplacementUsage{usage: usage}
	return err
}

// ReplacementCost is what making a replacement cost, or unknown when its maker didn't say.
type ReplacementCost struct {
	unknown bool
	cost    CostUSD
}

func UnknownReplacementCost() ReplacementCost {
	return ReplacementCost{unknown: true}
}

func (c ReplacementCost) Value() (CostUSD, bool) {
	return c.cost, !c.unknown
}

func (c ReplacementCost) MarshalJSONTo(enc *jsontext.Encoder) error {
	if c.unknown {
		return enc.WriteToken(jsontext.String("unknown"))
	}
	return c.cost.MarshalJSONTo(enc)
}

func (c *ReplacementCost) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		*c = UnknownReplacementCost()
		return readUnknown(dec)
	}
	var cost CostUSD
	err := cost.UnmarshalJSONFrom(dec)
	*c = ReplacementCost{cost: cost}
	return err
}

func readUnknown(dec *jsontext.Decoder) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if token.String() != "unknown" {
		return fmt.Errorf(`got %q, want "unknown" or a value`, token.String())
	}
	return nil
}

// ContextReplaced has Content stand for all that happened in the session up to UpTo, from the next turn to start on.
type ContextReplaced struct {
	SessionID SessionID          `json:"sessionId"`
	UpTo      LogPosition        `json:"upTo"`
	Content   ReplacementContent `json:"content"`
	Usage     ReplacementUsage   `json:"usage"`
	CostUSD   ReplacementCost    `json:"costUsd"`
}

func (ContextReplaced) Type() string {
	return "context-replaced.v1"
}

func (e ContextReplaced) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
