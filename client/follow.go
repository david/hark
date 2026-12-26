package client

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	idleTimeout = 45 * time.Second
	minBackoff  = 200 * time.Millisecond
	maxBackoff  = 5 * time.Second
)

// Event is an event of the log, or a transient one, which the server doesn't store: it has no position, 0 here.
type Event struct {
	Position   int64          `json:"position"`
	Type       string         `json:"type"`
	Tags       []string       `json:"tags"`
	Data       jsontext.Value `json:"data"`
	Metadata   jsontext.Value `json:"metadata"`
	RecordedAt string         `json:"recordedAt"`
	// Raw is the event as the server sent it.
	Raw string `json:"-"`
}

func (e Event) Name() string {
	name, _, _ := strings.Cut(e.Type, ".")
	return name
}

func (e Event) Transient() bool { return e.Position == 0 }

type State int

const (
	Live State = iota + 1
	Reconnecting
	// CaughtUp follows each Live once the events that the server already had are passed on. A server from before it said
	// so is taken to have caught up at its first keepalive.
	CaughtUp
)

type callbackError struct{ err error }

func (e callbackError) Error() string { return e.err.Error() }

// Follow resumes after the last stored event it passed on. A transient one is passed on whenever it comes, and again
// after a reconnect if it is still the latest.
func (c *Client) Follow(ctx context.Context, path string, since int64, onEvent func(Event) error, onState func(State, error)) error {
	last := since
	delay := minBackoff
	for {
		err := c.followOnce(ctx, path, last, func() {
			onState(Live, nil)
		}, func() {
			delay = minBackoff
		}, func() {
			onState(CaughtUp, nil)
		}, func(e Event) error {
			if !e.Transient() && e.Position <= last {
				return nil
			}
			if err := onEvent(e); err != nil {
				return callbackError{err}
			}
			if !e.Transient() {
				last = e.Position
			}
			return nil
		})
		var callbackErr callbackError
		var statusErr *StatusError
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &callbackErr):
			return callbackErr.err
		case errors.As(err, &statusErr) && statusErr.Code >= 400 && statusErr.Code < 500:
			return err
		case err == nil:
			err = errors.New("the stream ended")
		}
		onState(Reconnecting, err)
		if err := c.pause(ctx, delay); err != nil {
			return err
		}
		delay = min(2*delay, maxBackoff)
	}
}

// A stream that opens and fails at once, or with an error frame, mustn't reset the backoff: only an event or a
// keepalive shows it works.
func (c *Client) followOnce(ctx context.Context, path string, after int64, live, working, caughtUp func(), onEvent func(Event) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	errIdle := fmt.Errorf("nothing from the server for %s", c.idle)
	idle := time.AfterFunc(c.idle, func() { cancel(errIdle) })
	defer idle.Stop()
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	resp, err := c.open(ctx, path+separator+"follow=1", after)
	if err != nil {
		return idleOr(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server answered %s", resp.Status)
	}
	live()
	caught := false
	err = readFrames(resp.Body, func(line string) {
		idle.Reset(c.idle)
		if strings.HasPrefix(line, ":") {
			working()
			if !caught {
				caught = true
				caughtUp()
			}
		}
	}, func(frame Frame) error {
		working()
		var event Event
		if err := json.Unmarshal([]byte(frame.Data), &event); err != nil {
			return callbackError{fmt.Errorf("event %s %s: %w", frame.Event, frame.ID, err)}
		}
		event.Raw = frame.Data
		return onEvent(event)
	})
	return idleOr(ctx, err)
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func idleOr(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}
