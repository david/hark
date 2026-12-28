package events

import (
	"fmt"
	"strings"
	"unicode"
)

type ModelName struct {
	value string
}

func ParseModelName(raw string) (ModelName, error) {
	if raw == "" || raw == "none" || strings.ContainsFunc(raw, unicode.IsSpace) {
		return ModelName{}, fmt.Errorf("invalid model name %q: want non-blank text without whitespace, and not \"none\"", raw)
	}
	return ModelName{raw}, nil
}

func (n ModelName) String() string {
	return n.value
}

func (n ModelName) MarshalText() ([]byte, error) {
	return []byte(n.value), nil
}

func (n *ModelName) UnmarshalText(raw []byte) (err error) {
	*n, err = ParseModelName(string(raw))
	return err
}
