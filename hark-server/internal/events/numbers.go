package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
)

// Count is a non-negative integer, zero included; the set flag keeps its Go zero value invalid.
type Count struct {
	set   bool
	value int64
}

func NewCount(value int64) (Count, error) {
	if value < 0 {
		return Count{}, fmt.Errorf("count %d is negative", value)
	}
	return Count{true, value}, nil
}

func (c Count) Int() int64 {
	return c.value
}

func (c Count) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(c.value))
}

func (c *Count) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[int64](dec)
	if err != nil {
		return err
	}
	*c, err = NewCount(value)
	return err
}

// LogPosition is the position of an event in the log.
type LogPosition struct {
	value int64
}

func NewLogPosition(value int64) (LogPosition, error) {
	if value < 1 {
		return LogPosition{}, fmt.Errorf("log position %d is not at least 1", value)
	}
	return LogPosition{value}, nil
}

func (p LogPosition) Int() int64 {
	return p.value
}

func (p LogPosition) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(p.value))
}

func (p *LogPosition) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[int64](dec)
	if err != nil {
		return err
	}
	*p, err = NewLogPosition(value)
	return err
}

type ExitCode struct {
	set   bool
	value int
}

func NewExitCode(value int) (ExitCode, error) {
	if value < 0 || value > 255 {
		return ExitCode{}, fmt.Errorf("exit code %d is not in 0-255", value)
	}
	return ExitCode{true, value}, nil
}

func (c ExitCode) Int() int {
	return c.value
}

func (c ExitCode) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(int64(c.value)))
}

func (c *ExitCode) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[int](dec)
	if err != nil {
		return err
	}
	*c, err = NewExitCode(value)
	return err
}

type CostUSD struct {
	set   bool
	value float64
}

func NewCostUSD(value float64) (CostUSD, error) {
	if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return CostUSD{}, fmt.Errorf("cost %v is not a non-negative number", value)
	}
	return CostUSD{true, value}, nil
}

func (c CostUSD) Float() float64 {
	return c.value
}

func (c CostUSD) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Float(c.value))
}

func (c *CostUSD) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[float64](dec)
	if err != nil {
		return err
	}
	*c, err = NewCostUSD(value)
	return err
}

func decodeNumber[N int | int64 | float64](dec *jsontext.Decoder) (N, error) {
	var value N
	if dec.PeekKind() != '0' {
		return value, errors.New("want a number")
	}
	err := json.UnmarshalDecode(dec, &value)
	return value, err
}
