package events

import (
	"fmt"
	"regexp"
)

var runtimeNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type RuntimeName struct {
	value string
}

func ParseRuntimeName(raw string) (RuntimeName, error) {
	if !runtimeNamePattern.MatchString(raw) {
		return RuntimeName{}, fmt.Errorf("invalid runtime name %q: want 1-32 of a-z, 0-9 or '-', starting with a letter", raw)
	}
	return RuntimeName{raw}, nil
}

func (n RuntimeName) String() string {
	return n.value
}

func (n RuntimeName) MarshalText() ([]byte, error) {
	return []byte(n.value), nil
}

func (n *RuntimeName) UnmarshalText(raw []byte) (err error) {
	*n, err = ParseRuntimeName(string(raw))
	return err
}
