package scripted

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	runner "github.com/david/hark/hark-runner"
	"github.com/david/hark/hark-runner/protocol"
)

type Options struct {
	Script string `json:"script"`
}

// streamPace is the time from a word to the next in a streamed reply.
const streamPace = 5 * time.Millisecond

var (
	fakeUsage   = protocol.Usage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 80, CacheCreationTokens: 10}
	fakeCost    = 0.01
	fakeAPITime = int64(100)
)

type Runtime struct{}

// Open has only the scripted runtime.
func Open(start protocol.Start, _ *slog.Logger) (runner.Runtime, error) {
	if start.Runtime != "scripted" {
		return nil, errors.New("hark has no runtime " + start.Runtime)
	}
	return Runtime{}, nil
}

func (Runtime) Open(_ context.Context, spec protocol.Session, host runner.Host) (runner.Session, error) {
	var options Options
	if err := json.Unmarshal(spec.Options, &options, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("scripted runtime options: %w", err)
	}
	turns, err := parse(options.Script)
	if err != nil {
		return nil, err
	}
	return &session{spec: spec, host: host, turns: turns}, nil
}

type session struct {
	spec  protocol.Session
	host  runner.Host
	turns []turn

	mu          sync.Mutex
	replies     int
	interrupted bool
}

func (s *session) Turn(ctx context.Context, in protocol.TurnInput) (<-chan runner.Event, error) {
	if in.TurnNumber < 1 || in.TurnNumber > len(s.turns) {
		return nil, fmt.Errorf("the script has no turn %d", in.TurnNumber)
	}
	s.mu.Lock()
	s.interrupted = false
	s.mu.Unlock()
	events := make(chan runner.Event)
	go func() {
		defer close(events)
		s.run(ctx, in, s.turns[in.TurnNumber-1], events)
	}()
	return events, nil
}

func (s *session) run(ctx context.Context, in protocol.TurnInput, steps turn, events chan<- runner.Event) {
	result := runner.Event{Type: runner.TurnResult, Received: true, StopReason: "end_turn"}
	var stdout string
	send := func(e runner.Event) bool {
		// With both ready, select picks either: a stopped turn could go on.
		if ctx.Err() != nil {
			return false
		}
		select {
		case events <- e:
			return true
		case <-ctx.Done():
			return false
		}
	}
	reply := func(pieces ...string) bool {
		for _, event := range s.reply(pieces...) {
			if !send(event) {
				return false
			}
			if len(pieces) > 1 {
				time.Sleep(streamPace)
			}
		}
		return true
	}
	fail := func(err string) {
		result.StopReason, result.Errors = "none", []string{err}
		send(s.totals(result))
	}
	for _, st := range steps {
		if ctx.Err() != nil {
			return
		}
		if s.wasInterrupted() {
			result.StopReason = "interrupted"
			break
		}
		switch st.kind {
		case "bash":
			outs, errs := make([]protocol.BashResult, len(st.calls)), make([]error, len(st.calls))
			var running sync.WaitGroup
			for i, call := range st.calls {
				running.Go(func() { outs[i], errs[i] = s.host.Bash(ctx, call) })
			}
			running.Wait()
			if err := errors.Join(errs...); err != nil {
				fail(err.Error())
				return
			}
			stdout = outs[len(outs)-1].Stdout
		case "reply":
			if !reply(st.text) {
				return
			}
		case "stream":
			if !reply(strings.SplitAfter(st.text, " ")...) {
				return
			}
		case "reply-stdout":
			if !reply(stdout) {
				return
			}
		case "reply-input":
			var lines []string
			for _, message := range in.Messages {
				lines = append(lines, message.From+": "+message.Text)
				for _, image := range message.Images {
					lines = append(lines, fmt.Sprintf("[image %d] %s, %d bytes", image.Number, image.MediaType, len(image.Data)))
				}
			}
			if !reply(strings.Join(lines, "\n")) {
				return
			}
		case "fail":
			fail(st.text)
			return
		}
	}
	send(s.totals(result))
}

// totals reports the session's running totals, as Claude Code does: $0.01 and 100 ms per reply so far.
func (s *session) totals(result runner.Event) runner.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	cost, api := float64(s.replies)*fakeCost, int64(s.replies)*fakeAPITime
	result.RuntimeCostUSD, result.RuntimeAPIDurationMs = &cost, &api
	return result
}

func (s *session) reply(pieces ...string) []runner.Event {
	s.mu.Lock()
	s.replies++
	n := s.replies
	s.mu.Unlock()
	call := fmt.Sprintf("scripted-%d", n)
	var events []runner.Event
	for _, text := range pieces {
		if text != "" {
			events = append(events, runner.Event{Type: runner.TextDelta, CallID: call, Kind: runner.KindText, Text: text})
		}
	}
	return append(events, runner.Event{
		Type:             runner.MessageCompleted,
		CallID:           call,
		RuntimeMessageID: call,
		Model:            s.spec.Model,
		Usage:            fakeUsage,
		StopReason:       "end_turn",
	})
}

func (s *session) Interrupt(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interrupted = true
	return nil
}

func (s *session) wasInterrupted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.interrupted
}

func (s *session) Close() error {
	return nil
}
