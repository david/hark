package core

import (
	"fmt"
	"uuid"
)

// WindowID names one window of a client, such as a hark tui, for as long as it is open. It is never stored: it means
// nothing once the window closes. The zero value is no window.
type WindowID struct {
	value string
}

func ParseWindowID(raw string) (WindowID, error) {
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil() {
		return WindowID{}, fmt.Errorf("invalid window ID %q", raw)
	}
	return WindowID{id.String()}, nil
}

func (w WindowID) IsNone() bool { return w == WindowID{} }

func (w WindowID) String() string { return w.value }
