package core

import (
	"errors"
	"fmt"
	"sync"
	"time"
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

// windowBacklog is how many events a window may be behind before it takes no more.
const windowBacklog = 16

var (
	ErrWindowNotFollowing = errors.New("the window isn't following")
	ErrWindowBehind       = errors.New("the window is too far behind")
)

// Windows passes an event on to one window only. Unlike Transients it keeps nothing for whoever follows later, so what
// it delivers can't come up again, nor replace what Transients keeps.
type Windows struct {
	now       func() time.Time
	mu        sync.Mutex
	followers map[chan StoredEvent]windowFollower
}

type windowFollower struct {
	window WindowID
	item   QueryItem
}

func NewWindows(now func() time.Time) *Windows {
	return &Windows{now: now, followers: map[chan StoredEvent]windowFollower{}}
}

// Follow returns a channel of the events delivered to the window that match, until stop is called.
func (w *Windows) Follow(window WindowID, item QueryItem) (events <-chan StoredEvent, stop func()) {
	follower := make(chan StoredEvent, windowBacklog)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.followers[follower] = windowFollower{window, item}
	return follower, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.followers, follower)
	}
}

// Deliver never waits: it fails if the window doesn't follow, or is too far behind to take the event. A window may follow twice for a while, on a dead
// connection and on the one that replaced it, so every follower of the window gets it.
func (w *Windows) Deliver(window WindowID, actor Actor, client ClientLabel, event Event) error {
	encoded, err := toStored([]Event{event}, metadata{Actor: actor, Client: client})
	if err != nil {
		return err
	}
	sent := encoded[0]
	sent.RecordedAt = recordedAt(w.now())
	w.mu.Lock()
	defer w.mu.Unlock()
	err = ErrWindowNotFollowing
	delivered := false
	for events, follower := range w.followers {
		if follower.window != window || !follower.item.matches(sent) {
			continue
		}
		select {
		case events <- sent:
			delivered = true
		default:
			err = ErrWindowBehind
		}
	}
	if delivered {
		return nil
	}
	return err
}
