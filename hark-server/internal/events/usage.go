package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

type Usage struct {
	InputTokens         Count `json:"inputTokens"`
	OutputTokens        Count `json:"outputTokens"`
	CacheReadTokens     Count `json:"cacheReadTokens"`
	CacheCreationTokens Count `json:"cacheCreationTokens"`
}

func NewUsage(input, output, cacheRead, cacheCreation int64) (Usage, error) {
	var u Usage
	var errs [4]error
	u.InputTokens, errs[0] = NewCount(input)
	u.OutputTokens, errs[1] = NewCount(output)
	u.CacheReadTokens, errs[2] = NewCount(cacheRead)
	u.CacheCreationTokens, errs[3] = NewCount(cacheCreation)
	if err := errors.Join(errs[:]...); err != nil {
		return Usage{}, err
	}
	return u, nil
}

func NoUsage() Usage {
	u, _ := NewUsage(0, 0, 0, 0)
	return u
}

func (u Usage) Plus(other Usage) Usage {
	sum, _ := NewUsage(
		u.InputTokens.Int()+other.InputTokens.Int(),
		u.OutputTokens.Int()+other.OutputTokens.Int(),
		u.CacheReadTokens.Int()+other.CacheReadTokens.Int(),
		u.CacheCreationTokens.Int()+other.CacheCreationTokens.Int(),
	)
	return sum
}

func (u Usage) ContextTokens() Count {
	c, _ := NewCount(u.InputTokens.Int() + u.CacheReadTokens.Int() + u.CacheCreationTokens.Int())
	return c
}

type usageJSON Usage

func (u *Usage) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		return errors.New("usage must be an object")
	}
	var raw usageJSON
	if err := json.UnmarshalDecode(dec, &raw, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	if !raw.InputTokens.set || !raw.OutputTokens.set || !raw.CacheReadTokens.set || !raw.CacheCreationTokens.set {
		return errors.New("usage needs inputTokens, outputTokens, cacheReadTokens and cacheCreationTokens")
	}
	*u = Usage(raw)
	return nil
}
