package clienttest

import (
	"context"
	"fmt"
	"testing"
	"time"

	client "github.com/david/hark/hark-client"
)

// WaitTimeout is generous, because a stress run under -race slows everything down; a wait that succeeds returns at once.
const WaitTimeout = 30 * time.Second

// AwaitEvents waits until the session has n events of a type.
func AwaitEvents(socket, session, eventType string, n int) error {
	c, err := client.New(socket, "", "", "")
	if err != nil {
		return err
	}
	deadline := time.Now().Add(WaitTimeout)
	got := 0
	for time.Now().Before(deadline) {
		got = 0
		err := c.Stream(context.Background(), "/sessions/"+session+"/events?type="+eventType, func(frame client.Frame) error {
			if frame.ID != "" {
				got++
			}
			return nil
		})
		if err != nil {
			return err
		}
		if got >= n {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("session %s has %d %s events after %s, want %d", session, got, eventType, WaitTimeout, n)
}

// FollowUntil returns the events of a path up to the one that is done. It calls live once it follows.
func FollowUntil(t testing.TB, c *client.Client, path string, live func(), done func(client.Event) bool) []client.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), WaitTimeout)
	defer cancel()
	var seen []client.Event
	finished := false
	c.Follow(ctx, path, 0, func(e client.Event) error {
		seen = append(seen, e)
		if done(e) {
			finished = true
			cancel()
		}
		return nil
	}, func(state client.State, _ error) {
		if state == client.Live {
			live()
		}
	})
	if !finished {
		t.Fatalf("the stream ended early, after %+v", seen)
	}
	return seen
}
