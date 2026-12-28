package core

import (
	"slices"
	"sync"
	"time"
)

// Transients passes on events that are never stored, for facts of which only the latest matters. They have no position.
// It keeps the latest one, for whoever follows later. Every event replaces the one before it, whatever its type: that is
// enough for the one transient type there is.
type Transients struct {
	now       func() time.Time
	mu        sync.Mutex
	latest    *StoredEvent
	followers map[chan StoredEvent]QueryItem
}

func NewTransients(now func() time.Time) *Transients {
	return &Transients{now: now, followers: map[chan StoredEvent]QueryItem{}}
}

// Publish never waits for a follower: one that hasn't taken the event before this one gets only this one.
func (t *Transients) Publish(actor Actor, client ClientLabel, event Event) error {
	encoded, err := toStored([]Event{event}, metadata{Actor: actor, Client: client})
	if err != nil {
		return err
	}
	latest := encoded[0]
	t.mu.Lock()
	defer t.mu.Unlock()
	latest.RecordedAt = recordedAt(t.now())
	t.latest = &latest
	for follower, item := range t.followers {
		if item.matches(latest) {
			offer(follower, latest)
		}
	}
	return nil
}

// Follow returns a channel of the events that match, starting with the latest one if it does, until stop is called.
func (t *Transients) Follow(item QueryItem) (events <-chan StoredEvent, stop func()) {
	follower := make(chan StoredEvent, 1)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.followers[follower] = item
	if t.latest != nil && item.matches(*t.latest) {
		offer(follower, *t.latest)
	}
	return follower, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(t.followers, follower)
	}
}

// Only the holder of the lock sends, so once the channel is emptied there is room.
func offer(follower chan StoredEvent, event StoredEvent) {
	select {
	case <-follower:
	default:
	}
	follower <- event
}

func (i QueryItem) matches(event StoredEvent) bool {
	if len(i.Types) > 0 && !slices.Contains(i.Types, event.Type) {
		return false
	}
	return !slices.ContainsFunc(i.Tags, func(tag string) bool { return !slices.Contains(event.Tags, tag) })
}
