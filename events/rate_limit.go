package events

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"hark/core"
)

type RateLimitStatus struct {
	value string
}

var (
	RateLimitAllowed  = RateLimitStatus{"allowed"}
	RateLimitWarning  = RateLimitStatus{"allowed_warning"}
	RateLimitRejected = RateLimitStatus{"rejected"}
)

func ParseRateLimitStatus(raw string) (RateLimitStatus, error) {
	for _, status := range []RateLimitStatus{RateLimitAllowed, RateLimitWarning, RateLimitRejected} {
		if status.value == raw {
			return status, nil
		}
	}
	return RateLimitStatus{}, fmt.Errorf("invalid rate limit status %q: want allowed, allowed_warning or rejected", raw)
}

func (s RateLimitStatus) String() string {
	return s.value
}

func (s RateLimitStatus) MarshalText() ([]byte, error) {
	return []byte(s.value), nil
}

func (s *RateLimitStatus) UnmarshalText(raw []byte) (err error) {
	*s, err = ParseRateLimitStatus(string(raw))
	return err
}

type LimitType struct {
	value string
}

func ParseLimitType(raw string) (LimitType, error) {
	if raw == "" || len(raw) > 64 || strings.ContainsFunc(raw, unicode.IsSpace) {
		return LimitType{}, fmt.Errorf("invalid limit type %q: want 1-64 characters without whitespace", raw)
	}
	return LimitType{raw}, nil
}

func (t LimitType) String() string {
	return t.value
}

func (t LimitType) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *LimitType) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseLimitType(string(raw))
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

type RateLimitObserved struct {
	SessionID   SessionID       `json:"sessionId"`
	Status      RateLimitStatus `json:"status"`
	LimitType   LimitType       `json:"limitType"`
	ResetsAt    ResetTime       `json:"resetsAt"`
	Utilization Utilization     `json:"utilization"`
}

func (RateLimitObserved) Type() string {
	return "rate-limit-observed.v1"
}

func (e RateLimitObserved) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
