package runtimes

import (
	"context"
	"encoding/json/jsontext"
	"errors"
)

type Runtime interface {
	Open(ctx context.Context, spec SessionSpec, tools Tools) (Session, error)
}

// Compactor is a Runtime that can compact a session: it forks the runtime session in spec.Resume, compacts the fork and
// leaves the original as it was, so turns can run on it meanwhile. The fork can be resumed once Compact returns.
type Compactor interface {
	Compact(ctx context.Context, spec SessionSpec) (Compaction, error)
}

// Compaction is a compacted fork, with what compacting it used and cost, and the runtime's running total of the fork's
// cost when it was done, nil when not given, which may start from the original's.
type Compaction struct {
	RuntimeSessionID string   `json:"runtimeSessionId"`
	Trigger          string   `json:"trigger"`
	PreTokens        int64    `json:"preTokens"`
	Usage            Usage    `json:"usage"`
	CostUSD          float64  `json:"costUsd"`
	RuntimeCostUSD   *float64 `json:"runtimeCostUsd,omitempty"`
}

// Tools is hark's single tool. Its error is hark's own failure, never the command's.
type Tools interface {
	Bash(ctx context.Context, call BashCall) (BashResult, error)
}

type BashCall struct {
	Command     string            `json:"command"`
	Description string            `json:"description"`
	Env         map[string]string `json:"env,omitempty"`
	Stdin       string            `json:"stdin,omitempty"`
}

type BashResult struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

type Session interface {
	// Turn's channel carries the turn's events and is closed after one turn-result, or early when ctx ends,
	// and only after every Tools.Bash call the turn made has returned.
	Turn(ctx context.Context, in TurnInput) (<-chan Event, error)
	// Interrupt asks the running turn to stop soon; the turn still ends with a turn-result.
	Interrupt(ctx context.Context) error
	Close() error
}

type SessionSpec struct {
	SessionID    string         `json:"sessionId"`
	Model        string         `json:"model"`
	Effort       string         `json:"effort"`
	Cwd          string         `json:"cwd"`
	SystemPrompt string         `json:"systemPrompt"`
	Options      jsontext.Value `json:"options"`
	Resume       Resume         `json:"resume"`
}

// Resume is what a runtime needs to continue a session: the runtime session to resume, or "none", and hark's history
// before the current turn as a checkpoint text, for when it can't be resumed.
//
// Start is empty when the session already runs on that runtime session. Otherwise the first turn reports a binding with
// this start, and gives the model Briefing, if any, before its messages: what happened that the runtime session doesn't
// have. Copy has the turn run on a copy of the runtime session, which stays as it is; it needs a Start.
//
// Note goes before all of that, whenever the first turn reports a binding, also of a new runtime session. Before is the
// number of the turn the session was opened for: Checkpoint and Briefing tell of the turns before it, lost ones
// included, and Note of none.
type Resume struct {
	RuntimeSessionID string `json:"runtimeSessionId"`
	Checkpoint       string `json:"checkpoint"`
	Start            string `json:"start"`
	Copy             bool   `json:"copy"`
	Note             string `json:"note"`
	Briefing         string `json:"briefing"`
	Before           int    `json:"before"`
}

// ErrClosed is Turn's error for a Session that can run no more turns, such as one whose runtime process stopped.
// The caller opens a new Session, with a fresh Resume.
var ErrClosed = errors.New("the runtime session is closed")

// TurnInput's Missed are earlier turns the runtime may never have received, oldest first. It gives them to the model
// before the messages; of those that a text it sends with them, the Resume's, already tells of, only the images.
type TurnInput struct {
	TurnID     string         `json:"turnId"`
	TurnNumber int            `json:"turnNumber"`
	Missed     []MissedTurn   `json:"missed,omitempty"`
	Messages   []InputMessage `json:"messages"`
}

// MissedTurn's Note tells the model how the turn ended and whether its messages still count.
type MissedTurn struct {
	Number   int            `json:"number"`
	Note     string         `json:"note"`
	Messages []InputMessage `json:"messages"`
}

type InputMessage struct {
	MessageID string       `json:"messageId"`
	From      string       `json:"from"`
	Text      string       `json:"text"`
	Images    []InputImage `json:"images,omitempty"`
}

// InputImage is an image a message carries: n in its [image n] tag, its media type and its bytes.
type InputImage struct {
	Number    int    `json:"number"`
	MediaType string `json:"mediaType"`
	Data      []byte `json:"data"`
}

const (
	TextDelta        = "text-delta"
	BlockEnded       = "block-ended"
	MessageCompleted = "message-completed"
	TurnResult       = "turn-result"
	SessionBound     = "runtime-session-bound"
	RateLimit        = "rate-limit"
	Compacted        = "compacted"
	ContextWindow    = "context-window"
)

const (
	KindText     = "text"
	KindThinking = "thinking"
)

// Event is one of the types above. CallID is the runtime's own key for one model call; the loop maps it to a hark message.
// Received, in a turn-result, says that the model's side wrote the result, so it has the turn's messages; a result the
// runtime makes up itself, as when its process never started, leaves it false. RuntimeCostUSD is the runtime session's
// running total, and TurnCostUSD what the turn itself cost; nil when not given. CopyOf, in a runtime-session-bound, is
// the runtime session that was copied, if any.
type Event struct {
	Type                 string            `json:"type"`
	CallID               string            `json:"callId,omitempty"`
	Kind                 string            `json:"kind,omitempty"`
	Text                 string            `json:"text,omitempty"`
	RuntimeMessageID     string            `json:"runtimeMessageId,omitempty"`
	Model                string            `json:"model,omitempty"`
	StopReason           string            `json:"stopReason,omitempty"`
	RuntimeSessionID     string            `json:"runtimeSessionId,omitempty"`
	Start                string            `json:"start,omitempty"`
	CopyOf               string            `json:"copyOf,omitempty"`
	RateLimits           []RateLimitWindow `json:"rateLimits,omitempty"`
	Trigger              string            `json:"trigger,omitempty"`
	PreTokens            int64             `json:"preTokens,omitempty"`
	ContextWindow        int64             `json:"contextWindow,omitempty"`
	Errors               []string          `json:"errors,omitempty"`
	Usage                Usage             `json:"usage"`
	RuntimeCostUSD       *float64          `json:"runtimeCostUsd,omitempty"`
	TurnCostUSD          *float64          `json:"turnCostUsd,omitempty"`
	RuntimeAPIDurationMs *int64            `json:"runtimeApiDurationMs,omitempty"`
	Received             bool              `json:"received,omitempty"`
}

// RateLimitWindow is one of the limits a rate-limit event lists, which are all there are: the runtime's name for it, how
// much of it is used, from 0 to 1, and its reset in epoch seconds; the pointers are nil when not given.
type RateLimitWindow struct {
	Name        string   `json:"name"`
	Utilization *float64 `json:"utilization,omitempty"`
	ResetsAt    *int64   `json:"resetsAt,omitempty"`
}

type Usage struct {
	InputTokens         int64 `json:"inputTokens"`
	OutputTokens        int64 `json:"outputTokens"`
	CacheReadTokens     int64 `json:"cacheReadTokens"`
	CacheCreationTokens int64 `json:"cacheCreationTokens"`
}

func (u Usage) Plus(other Usage) Usage {
	return Usage{
		InputTokens:         u.InputTokens + other.InputTokens,
		OutputTokens:        u.OutputTokens + other.OutputTokens,
		CacheReadTokens:     u.CacheReadTokens + other.CacheReadTokens,
		CacheCreationTokens: u.CacheCreationTokens + other.CacheCreationTokens,
	}
}
