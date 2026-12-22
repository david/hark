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

type Event struct {
	Position   int64          `json:"position"`
	Type       string         `json:"type"`
	Tags       []string       `json:"tags"`
	Data       jsontext.Value `json:"data"`
	Metadata   jsontext.Value `json:"metadata"`
	RecordedAt string         `json:"recordedAt"`
}

func (e Event) Name() string {
	name, _, _ := strings.Cut(e.Type, ".")
	return name
}

type State int

const (
	Live State = iota + 1
	Reconnecting
)

type callbackError struct{ err error }

func (e callbackError) Error() string { return e.err.Error() }

func (c *Client) Follow(ctx context.Context, path string, since int64, onEvent func(Event) error, onState func(State, error)) error {
	last := since
	delay := minBackoff
	for {
		err := c.followOnce(ctx, path, last, func() {
			onState(Live, nil)
		}, func() {
			delay = minBackoff
		}, func(e Event) error {
			if e.Position <= last {
				return nil
			}
			if err := onEvent(e); err != nil {
				return callbackError{err}
			}
			last = e.Position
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
func (c *Client) followOnce(ctx context.Context, path string, after int64, live, working func(), onEvent func(Event) error) error {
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
	err = readFrames(resp.Body, func(line string) {
		idle.Reset(c.idle)
		if strings.HasPrefix(line, ":") {
			working()
		}
	}, func(frame Frame) error {
		if frame.ID == "" {
			return nil
		}
		working()
		var event Event
		if err := json.Unmarshal([]byte(frame.Data), &event); err != nil {
			return callbackError{fmt.Errorf("event %s: %w", frame.ID, err)}
		}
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
