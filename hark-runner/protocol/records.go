package protocol

import "errors"

const (
	RecordText             = "text"
	RecordMessageCompleted = "message-completed"
	RecordToolRequested    = "tool-requested"
	RecordToolCompleted    = "tool-completed"
	RecordBound            = "bound"
	RecordContextWindow    = "context-window"
	RecordTurnEnded        = "turn-ended"
	// RecordProcessStarted tells of a process group, for the server to end if the runner dies: that of a command, or of
	// the runtime itself, with no ToolCallID.
	RecordProcessStarted = "process-started"
	// RecordClosed says that the turn didn't start, as the runtime takes no more turns, and that the runner leaves.
	RecordClosed = "closed"
	// RecordRateLimits has no Seq: only the latest matters.
	RecordRateLimits = "rate-limits"
)

// Record is something that happened in a turn. The server handles a runner's records in the order of Seq, each once: the
// runner sends one again, unchanged, until it has the answer. The server may be newer than the runner or older, so fields
// and types are only ever added, and what isn't known is ignored or answered with Failed.
type Record struct {
	Seq        int64       `json:"seq,omitempty"`
	Type       string      `json:"type"`
	TurnID     string      `json:"turnId"`
	MessageID  string      `json:"messageId,omitempty"`
	Text       string      `json:"text,omitempty"`
	Thinking   bool        `json:"thinking,omitempty"`
	ToolCallID string      `json:"toolCallId,omitempty"`
	Call       *BashCall   `json:"call,omitempty"`
	Result     *BashResult `json:"result,omitempty"`
	Group      int         `json:"group,omitempty"`
	Event      *Event      `json:"event,omitempty"`
	Outcome    *Outcome    `json:"outcome,omitempty"`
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

// Event is what the runtime told, in a record of RecordMessageCompleted, RecordBound, RecordContextWindow or
// RecordRateLimits. CopyOf, of a binding, is the runtime session that was copied, if any. The server goes by the
// record's type, not by Type, and has no use for CallID and Received: they are there as runners have always sent them.
type Event struct {
	Type             string            `json:"type"`
	CallID           string            `json:"callId,omitempty"`
	RuntimeMessageID string            `json:"runtimeMessageId,omitempty"`
	Model            string            `json:"model,omitempty"`
	StopReason       string            `json:"stopReason,omitempty"`
	RuntimeSessionID string            `json:"runtimeSessionId,omitempty"`
	Start            string            `json:"start,omitempty"`
	CopyOf           string            `json:"copyOf,omitempty"`
	RateLimits       []RateLimitWindow `json:"rateLimits,omitempty"`
	ContextWindow    int64             `json:"contextWindow,omitempty"`
	Usage            Usage             `json:"usage"`
	Received         bool              `json:"received,omitempty"`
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

// Outcome is how a turn ended, failed if there are Errors. ContextTokens are those of its last model call. RuntimeCostUSD
// is the runtime session's running total, and TurnCostUSD what the turn itself cost; nil when not given. Received says
// that the model has the turn's messages: the server gives those of a turn without it again, as missed.
type Outcome struct {
	Errors               []string `json:"errors,omitempty"`
	StopReason           string   `json:"stopReason"`
	Usage                Usage    `json:"usage"`
	ContextTokens        int64    `json:"contextTokens"`
	RuntimeCostUSD       *float64 `json:"runtimeCostUsd,omitempty"`
	TurnCostUSD          *float64 `json:"turnCostUsd,omitempty"`
	RuntimeAPIDurationMs *int64   `json:"runtimeApiDurationMs,omitempty"`
	Received             bool     `json:"received"`
}

// Refused is the server's answer to a record of a turn that has ended or whose session was killed: nothing new may be
// recorded then.
type Refused struct{ Reason string }

func (e Refused) Error() string { return e.Reason }

// Failed is the server's answer to a record that it couldn't record.
type Failed struct{ Reason string }

func (e Failed) Error() string { return e.Reason }

// Answer is a Refused or a Failed as the server sends it, or neither once the record is recorded.
type Answer struct {
	Refused string `json:"refused,omitempty"`
	Failed  string `json:"failed,omitempty"`
}

// AnswerTo turns what came of a record into its answer.
func AnswerTo(err error) Answer {
	var refused Refused
	switch {
	case err == nil:
		return Answer{}
	case errors.As(err, &refused):
		return Answer{Refused: refused.Reason}
	}
	return Answer{Failed: err.Error()}
}

func (a Answer) Err() error {
	switch {
	case a.Refused != "":
		return Refused{a.Refused}
	case a.Failed != "":
		return Failed{a.Failed}
	}
	return nil
}
