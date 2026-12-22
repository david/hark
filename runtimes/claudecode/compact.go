package claudecode

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"hark/runtimes"
)

// forkExit is how long a compacted fork gets to exit by itself: claude saves the session's totals as it does, and a
// fork that lost them would count its cost from another total than the one reported.
const forkExit = 10 * time.Second

// Compact is where hark relies on how Claude Code compacts, as seen with 2.1.354:
//   - --resume ID --fork-session --session-id NEW copies the session as NEW and leaves ID as it was. The other flags,
//     the system prompt and the tool are the live session's, so the fork reads its cache.
//   - A user message that is only /compact runs the command, but only with client_composed false. Otherwise the model
//     gets it as text: a normal, paid turn.
//   - A status line with compact_result success and a compact_boundary line say that it compacted. The result proves
//     nothing: with no messages to compact it is a success too, and says so only in its text.
//   - The tokens and cost are in the result's model_usage_since_last_result; its usage and its API time are zero.
//     total_cost_usd may start from the original's total.
//   - Once claude has exited, --resume NEW continues from the summary.
//
// A fork whose compaction didn't finish is never resumed: what it holds is unknown.
func (r *Runtime) Compact(ctx context.Context, spec runtimes.SessionSpec) (runtimes.Compaction, error) {
	id := spec.Resume.RuntimeSessionID
	if id == "none" || !r.hasTranscript(id) {
		return runtimes.Compaction{}, errors.New("Claude Code has no transcript of the session to fork")
	}
	ctx, cancel := context.WithTimeout(ctx, r.cfg.CompactTimeout)
	defer cancel()
	fork := r.cfg.NewID().String()
	s := &session{rt: r, spec: spec, tools: noTools{}}
	defer s.Close()
	p, err := s.startProc(ctx, start{sessionID: fork, forkOf: id})
	if err != nil {
		return runtimes.Compaction{}, err
	}
	t := &turn{inbox: newInbox(), done: make(chan struct{})}
	s.mu.Lock()
	s.turn = t
	s.mu.Unlock()
	defer s.endTurn(t)
	if err := p.write(userLine{Type: "user", Message: userMessage{Role: "user", Content: []contentBlock{{Type: "text", Text: "/compact"}}}}); err != nil {
		return runtimes.Compaction{}, fmt.Errorf("writing to claude failed: %w", err)
	}
	c := compacting{fork: fork, tr: newTranslator(spec.Model)}
	for {
		exited := false
		select {
		case <-t.inbox.signal:
		case <-p.done:
			exited = true
		case <-ctx.Done():
			p.stop(0)
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return runtimes.Compaction{}, fmt.Errorf("claude did not compact the session within %s", r.cfg.CompactTimeout)
			}
			return runtimes.Compaction{}, ctx.Err()
		}
		for _, l := range t.inbox.take() {
			if l.barrier != nil {
				close(l.barrier)
				continue
			}
			if l.Type == "result" {
				done, err := c.result(l.raw)
				p.stop(forkExit)
				return done, err
			}
			c.line(l)
		}
		if exited {
			return runtimes.Compaction{}, errors.New(p.failure("claude exited"))
		}
	}
}

type compacting struct {
	fork      string
	tr        *translator
	succeeded bool
	boundary  *runtimes.Event
}

func (c *compacting) line(l line) {
	if l.Type == "system" && l.Subtype == "status" {
		var status struct {
			CompactResult string `json:"compact_result"`
		}
		if json.Unmarshal(l.raw, &status) == nil && status.CompactResult != "" {
			c.succeeded = status.CompactResult == "success"
		}
	}
	for _, e := range c.tr.translate(l) {
		if e.Type == runtimes.Compacted {
			c.boundary = &e
		}
	}
}

func (c *compacting) result(raw []byte) (runtimes.Compaction, error) {
	var ended runtimes.Event
	for _, e := range c.tr.result(raw) {
		if e.Type == runtimes.TurnResult {
			ended = e
		}
	}
	if len(ended.Errors) > 0 {
		return runtimes.Compaction{}, errors.New(strings.Join(ended.Errors, "\n"))
	}
	var said struct {
		SessionID string `json:"session_id"`
		Result    string `json:"result"`
		Models    map[string]struct {
			Input         int64   `json:"inputTokens"`
			Output        int64   `json:"outputTokens"`
			CacheRead     int64   `json:"cacheReadInputTokens"`
			CacheCreation int64   `json:"cacheCreationInputTokens"`
			CostUSD       float64 `json:"costUSD"`
		} `json:"model_usage_since_last_result"`
	}
	if err := json.Unmarshal(raw, &said); err != nil {
		return runtimes.Compaction{}, fmt.Errorf("claude's result could not be read: %w", err)
	}
	switch {
	case (!c.succeeded || c.boundary == nil) && strings.TrimSpace(said.Result) != "":
		return runtimes.Compaction{}, errors.New("Claude Code did not compact the session: " + strings.TrimSpace(said.Result))
	case !c.succeeded || c.boundary == nil:
		return runtimes.Compaction{}, errors.New("Claude Code did not compact the session and gave no reason")
	case said.SessionID != c.fork:
		return runtimes.Compaction{}, errors.New("Claude Code did not fork the session under the ID it was given")
	}
	done := runtimes.Compaction{
		RuntimeSessionID: c.fork,
		Trigger:          c.boundary.Trigger,
		PreTokens:        c.boundary.PreTokens,
		RuntimeCostUSD:   ended.RuntimeCostUSD,
	}
	for _, m := range said.Models {
		done.Usage = done.Usage.Plus(runtimes.Usage{InputTokens: m.Input, OutputTokens: m.Output, CacheReadTokens: m.CacheRead, CacheCreationTokens: m.CacheCreation})
		done.CostUSD += m.CostUSD
	}
	return done, nil
}

// noTools keeps the bash tool in the fork's requests, which its cache needs, and refuses to run anything.
type noTools struct{}

func (noTools) Bash(context.Context, runtimes.BashCall) (runtimes.BashResult, error) {
	return runtimes.BashResult{}, errors.New("no command runs while the session is compacted")
}
