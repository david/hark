package events

import (
	"encoding/json/jsontext"
	"errors"
)

type RuntimeCost struct {
	set  bool
	none bool
	cost CostUSD
}

func NoRuntimeCost() RuntimeCost {
	return RuntimeCost{set: true, none: true}
}

func NewRuntimeCost(value float64) (RuntimeCost, error) {
	cost, err := NewCostUSD(value)
	if err != nil {
		return RuntimeCost{}, err
	}
	return RuntimeCost{set: true, cost: cost}, nil
}

func (c RuntimeCost) Value() (float64, bool) {
	return c.cost.Float(), !c.none
}

func (c RuntimeCost) MarshalJSONTo(enc *jsontext.Encoder) error {
	if c.none {
		return enc.WriteToken(jsontext.String("none"))
	}
	return c.cost.MarshalJSONTo(enc)
}

func (c *RuntimeCost) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "none" {
			return errors.New(`a runtime total is a number or "none"`)
		}
		*c = NoRuntimeCost()
		return nil
	}
	var cost CostUSD
	if err := cost.UnmarshalJSONFrom(dec); err != nil {
		return err
	}
	*c = RuntimeCost{set: true, cost: cost}
	return nil
}

type RuntimeDuration struct {
	set   bool
	none  bool
	count Count
}

func NoRuntimeDuration() RuntimeDuration {
	return RuntimeDuration{set: true, none: true}
}

func NewRuntimeDuration(ms int64) (RuntimeDuration, error) {
	count, err := NewCount(ms)
	if err != nil {
		return RuntimeDuration{}, err
	}
	return RuntimeDuration{set: true, count: count}, nil
}

func (d RuntimeDuration) Value() (int64, bool) {
	return d.count.Int(), !d.none
}

func (d RuntimeDuration) MarshalJSONTo(enc *jsontext.Encoder) error {
	if d.none {
		return enc.WriteToken(jsontext.String("none"))
	}
	return d.count.MarshalJSONTo(enc)
}

func (d *RuntimeDuration) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "none" {
			return errors.New(`a runtime total is a number or "none"`)
		}
		*d = NoRuntimeDuration()
		return nil
	}
	var count Count
	if err := count.UnmarshalJSONFrom(dec); err != nil {
		return err
	}
	*d = RuntimeDuration{set: true, count: count}
	return nil
}
