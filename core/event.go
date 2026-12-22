package core

import (
	"encoding/json/v2"
	"fmt"
	"reflect"
)

type Event interface {
	Type() string
	Tags() []Tag
}

func Encode(v any) ([]byte, error) {
	if err := refuseZeroFields(v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func Decode[E Event](data []byte) (E, error) {
	var event E
	if err := json.Unmarshal(data, &event, json.RejectUnknownMembers(true)); err != nil {
		return event, err
	}
	return event, refuseZeroFields(event)
}

func refuseZeroFields(v any) error {
	for field, value := range reflect.ValueOf(v).Fields() {
		if value.IsZero() {
			return fmt.Errorf("%T has no %s", v, field.Name)
		}
	}
	return nil
}
