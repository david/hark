package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/david/hark/hark-server/internal/core"
)

// LimitName is the runtime's own name for a limit's window, such as five_hour.
type LimitName struct {
	value string
}

func ParseLimitName(raw string) (LimitName, error) {
	if raw == "" || len(raw) > 64 || strings.ContainsFunc(raw, unicode.IsSpace) {
		return LimitName{}, fmt.Errorf("invalid limit name %q: want 1-64 characters without whitespace", raw)
	}
	return LimitName{raw}, nil
}

func (n LimitName) String() string {
	return n.value
}

func (n LimitName) MarshalText() ([]byte, error) {
	return []byte(n.value), nil
}

func (n *LimitName) UnmarshalText(raw []byte) (err error) {
	*n, err = ParseLimitName(string(raw))
	return err
}

type ResetTime struct {
	value string
}

func NoResetTime() ResetTime {
	return ResetTime{"none"}
}

func NewResetTime(at time.Time) ResetTime {
	return ResetTime{at.UTC().Format(time.RFC3339)}
}

func ParseResetTime(raw string) (ResetTime, error) {
	if raw == "none" {
		return NoResetTime(), nil
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil || !strings.HasSuffix(raw, "Z") {
		return ResetTime{}, fmt.Errorf(`invalid reset time %q: want RFC 3339 UTC or "none"`, raw)
	}
	return NewResetTime(at), nil
}

func (t ResetTime) String() string {
	return t.value
}

func (t ResetTime) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *ResetTime) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseResetTime(string(raw))
	return err
}

type Utilization struct {
	set   bool
	none  bool
	value float64
}

func NoUtilization() Utilization {
	return Utilization{set: true, none: true}
}

func NewUtilization(value float64) (Utilization, error) {
	if value < 0 || value != value {
		return Utilization{}, fmt.Errorf("utilization %v is negative", value)
	}
	return Utilization{set: true, value: value}, nil
}

func (u Utilization) MarshalJSONTo(enc *jsontext.Encoder) error {
	if u.none {
		return enc.WriteToken(jsontext.String("none"))
	}
	return enc.WriteToken(jsontext.Float(u.value))
}

func (u *Utilization) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "none" {
			return errors.New(`utilization is a number or "none"`)
		}
		*u = NoUtilization()
		return nil
	}
	value, err := decodeNumber[float64](dec)
	if err != nil {
		return err
	}
	*u, err = NewUtilization(value)
	return err
}

// RateLimitWindow is one limit: how much of it is used, 1 being all of it, and when it starts again from nothing.
type RateLimitWindow struct {
	Name        LimitName   `json:"name"`
	Utilization Utilization `json:"utilization"`
	ResetsAt    ResetTime   `json:"resetsAt"`
}

// RateLimitWindows may be empty; the set flag keeps its Go zero value invalid.
type RateLimitWindows struct {
	set     bool
	windows []RateLimitWindow
}

func NewRateLimitWindows(windows []RateLimitWindow) (RateLimitWindows, error) {
	var names []LimitName
	for _, window := range windows {
		if window.Name == (LimitName{}) || window.Utilization == (Utilization{}) || window.ResetsAt == (ResetTime{}) {
			return RateLimitWindows{}, errors.New("a rate limit window is incomplete")
		}
		if slices.Contains(names, window.Name) {
			return RateLimitWindows{}, fmt.Errorf("two rate limit windows are named %s", window.Name)
		}
		names = append(names, window.Name)
	}
	return RateLimitWindows{true, slices.Clone(windows)}, nil
}

func (w RateLimitWindows) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, append([]RateLimitWindow{}, w.windows...))
}

func (w *RateLimitWindows) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("windows must be an array")
	}
	var windows []RateLimitWindow
	if err := json.UnmarshalDecode(dec, &windows, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	list, err := NewRateLimitWindows(windows)
	*w = list
	return err
}

// RateLimitObserved is every limit a runtime reported at once, so a limit it doesn't list doesn't exist. It is transient:
// published to followers, never stored.
type RateLimitObserved struct {
	SessionID SessionID        `json:"sessionId"`
	Windows   RateLimitWindows `json:"windows"`
}

func (RateLimitObserved) Type() string {
	return "rate-limit-observed.v1"
}

func (e RateLimitObserved) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
