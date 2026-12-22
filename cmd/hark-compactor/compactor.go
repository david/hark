package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"hark/client"
)

type compactor struct {
	c        *client.Client
	opts     options
	now      func() time.Time
	tick     time.Duration
	out, log io.Writer

	position int64
	sessions map[string]*session
}

// run decides only once it has read the log to its end, so it never acts on a state that has passed. What it follows
// only wakes it up.
func (c *compactor) run(ctx context.Context) error {
	if err := c.catchUp(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wake := make(chan struct{}, 1)
	followed := make(chan error, 1)
	since := c.position
	go func() {
		followed <- c.c.Follow(ctx, "/events?type="+eventTypes, since, func(client.Event) error {
			select {
			case wake <- struct{}{}:
			default:
			}
			return nil
		}, func(state client.State, err error) {
			if state == client.Reconnecting {
				c.logf("reconnecting: %v", err)
			}
		})
	}()
	for {
		wait := c.decide(ctx)
		select {
		case <-wake:
		case <-time.After(wait):
		case err := <-followed:
			return err
		}
		for {
			err := c.catchUp(ctx)
			if err == nil {
				break
			}
			if ctx.Err() == nil {
				c.logf("reading the log: %v", err)
			}
			select {
			case <-time.After(c.tick):
			case err := <-followed:
				return err
			}
		}
	}
}

func (c *compactor) catchUp(ctx context.Context) error {
	return c.stream(ctx, "/events?type="+eventTypes+"&since="+strconv.FormatInt(c.position, 10), func(e client.Event) error {
		var data struct {
			SessionID string `json:"sessionId"`
		}
		err := json.Unmarshal(e.Data, &data)
		if err == nil {
			if c.sessions[data.SessionID] == nil {
				c.sessions[data.SessionID] = &session{}
			}
			err = c.sessions[data.SessionID].apply(e)
		}
		if err != nil {
			c.logf("event %d: %v", e.Position, err)
		}
		c.position = e.Position
		return nil
	})
}

func (c *compactor) stream(ctx context.Context, path string, event func(client.Event) error) error {
	return c.c.Stream(ctx, path, func(frame client.Frame) error {
		var e client.Event
		if err := json.Unmarshal([]byte(frame.Data), &e); err != nil {
			return err
		}
		return event(e)
	})
}

// tooLarge says whether a context has reached either limit. A window of 0 isn't known.
func (o options) tooLarge(context, window int64) bool {
	return o.MaxTokens > 0 && context >= o.MaxTokens ||
		o.MaxPercent > 0 && window > 0 && context*100 >= o.MaxPercent*window
}

// decide compacts the sessions that are due and says how long to wait for the next one. That is never longer than a
// tick, as timers stand still while the machine is suspended and the cache's lifetime doesn't.
func (c *compactor) decide(ctx context.Context) time.Duration {
	now := c.now()
	wait := c.tick
	for id, s := range c.sessions {
		if s.compacting || s.context == 0 {
			continue
		}
		due, err := c.check(ctx, id, s, now)
		var status *client.StatusError
		switch {
		case err == nil:
			wait = min(wait, max(due, 0))
		case errors.As(err, &status):
			c.logf("session %s: %v", id, err)
			s.context = 0
		case ctx.Err() == nil:
			c.logf("session %s: %v", id, err)
		}
	}
	return wait
}

// check compacts the session if it's time, or says how long that will take. For its size it does so while the next turn
// runs too, or a session with messages always waiting would never be compacted: the server waits for that turn's end.
// A session it leaves alone for good gets
// no context, so it isn't looked at again before another turn ends. So does one the server refuses to compact; a
// request that never reached the server is tried again.
func (c *compactor) check(ctx context.Context, id string, s *session, now time.Time) (time.Duration, error) {
	leave := func() (time.Duration, error) {
		s.context = 0
		return c.tick, nil
	}
	reason := "idle"
	if c.opts.tooLarge(s.context, s.window) {
		reason = "size"
	} else if s.context < c.opts.MinTokens {
		return leave()
	} else if s.running {
		return c.tick, nil
	}
	if now.Sub(s.ended) >= c.opts.Deadline.Duration {
		return leave()
	}
	if s.lastUse.IsZero() {
		var err error
		if s.lastUse, err = c.cacheUse(ctx, id, s.answered); err != nil {
			return 0, err
		}
	}
	unused := now.Sub(s.lastUse)
	if unused >= c.opts.Deadline.Duration {
		return leave()
	}
	if reason == "idle" && unused < c.opts.Idle.Duration {
		return c.opts.Idle.Duration - unused, nil
	}
	session, err := c.c.Session(ctx, id)
	if err != nil {
		return 0, err
	}
	if session.Status == "killed" || session.Status == "archived" || session.Runtime != "claude-code" {
		return leave()
	}
	if reason == "idle" && session.SpawnedBy != "none" && !c.opts.Children {
		return leave()
	}
	if reason == "idle" && session.Status == "running" {
		return c.tick, nil
	}
	answer, err := c.c.Call(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/compact", nil)
	if err != nil {
		return 0, err
	}
	var requested struct {
		Position int64 `json:"position"`
	}
	if err := json.Unmarshal(answer, &requested); err != nil {
		return 0, err
	}
	line, err := json.Marshal(struct {
		SessionID     string `json:"sessionId"`
		Reason        string `json:"reason"`
		ContextTokens int64  `json:"contextTokens"`
		Position      int64  `json:"position"`
	}{id, reason, s.context, requested.Position})
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(c.out, "%s\n", line)
	return leave()
}

// cacheUse is when the last answer of the turn that started at position was complete. Its request used the cache
// when it was sent, so up to as long before as the answer took: --deadline leaves room for that. The turn's end
// would be wrong: a command may have run for an hour before the turn was interrupted.
func (c *compactor) cacheUse(ctx context.Context, id string, position int64) (time.Time, error) {
	var last time.Time
	err := c.stream(ctx, "/sessions/"+url.PathEscape(id)+"/events?type=assistant-message-completed&since="+strconv.FormatInt(position, 10), func(e client.Event) error {
		at, err := time.Parse(time.RFC3339, e.RecordedAt)
		last = at
		return err
	})
	return last, err
}

func (c *compactor) logf(format string, args ...any) {
	fmt.Fprintf(c.log, "hark-compactor: "+format+"\n", args...)
}
