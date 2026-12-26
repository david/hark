// Package runner runs one session's runtime and its commands, apart from the server, which keeps the log and decides.
// A runner takes orders from the server and sends it records of what happens.
package runner

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"time"

	"hark/executor"
	"hark/runtimes"
)

// Start is all a runner is given when it starts. It holds secrets, so it is never in arguments, logs or the environment.
type Start struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	Socket string `json:"socket"`

	// Settings are the runtime's own.
	Runtime  string               `json:"runtime"`
	Settings jsontext.Value       `json:"settings"`
	Session  runtimes.SessionSpec `json:"session"`

	// Token and Parent are what the session's commands get as HARK_SESSION_TOKEN and HARK_PARENT_ID, the last empty
	// when no session spawned it.
	Token      string           `json:"token"`
	Parent     string           `json:"parent"`
	HarkPath   string           `json:"harkPath"`
	Middleware []executor.Entry `json:"middleware"`
	MaxOutput  int64            `json:"maxOutput"`
	SpillDir   string           `json:"spillDir"`
	TextFlush  time.Duration    `json:"textFlush"`
	// Patience is how long the runner goes on without a server.
	Patience time.Duration `json:"patience"`
}

const (
	// OrderWelcome comes first on each connection.
	OrderWelcome = "welcome"
	// OrderTurn starts a turn. The server gives one only after the end of the last was recorded.
	OrderTurn = "turn"
	// OrderInterrupt asks the turn TurnID to stop soon; one that isn't running is ignored.
	OrderInterrupt = "interrupt"
	// OrderStop ends the turn, if one runs, and then the runner.
	OrderStop = "stop"
)

// Order is something that holds from then on, so an order that comes again changes nothing. A runner ignores a type that it
// doesn't know: the server may be newer.
type Order struct {
	Type   string `json:"type"`
	TurnID string `json:"turnId,omitempty"`
	Turn   *Turn  `json:"turn,omitempty"`
}

// Turn's Window is the one its commands get as HARK_WINDOW_ID, if any.
type Turn struct {
	Input  runtimes.TurnInput `json:"input"`
	Window string             `json:"window,omitempty"`
}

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
	Seq        int64                `json:"seq,omitempty"`
	Type       string               `json:"type"`
	TurnID     string               `json:"turnId"`
	MessageID  string               `json:"messageId,omitempty"`
	Text       string               `json:"text,omitempty"`
	Thinking   bool                 `json:"thinking,omitempty"`
	ToolCallID string               `json:"toolCallId,omitempty"`
	Call       *runtimes.BashCall   `json:"call,omitempty"`
	Result     *runtimes.BashResult `json:"result,omitempty"`
	Group      int                  `json:"group,omitempty"`
	Event      *runtimes.Event      `json:"event,omitempty"`
	Outcome    *Outcome             `json:"outcome,omitempty"`
}

// Outcome is how a turn ended, failed if there are Errors. ContextTokens are those of its last model call.
type Outcome struct {
	Errors               []string       `json:"errors,omitempty"`
	StopReason           string         `json:"stopReason"`
	Usage                runtimes.Usage `json:"usage"`
	ContextTokens        int64          `json:"contextTokens"`
	RuntimeCostUSD       *float64       `json:"runtimeCostUsd,omitempty"`
	TurnCostUSD          *float64       `json:"turnCostUsd,omitempty"`
	RuntimeAPIDurationMs *int64         `json:"runtimeApiDurationMs,omitempty"`
	Received             bool           `json:"received"`
}

// Server is what a runner needs of the server.
type Server interface {
	// Orders passes on what the server orders, as it comes. turn is the last turn that the runner was given, which the
	// server then doesn't give again. It returns once obey fails, ctx ends or the server is gone.
	Orders(ctx context.Context, turn string, obey func(Order) error) error
	// Record returns once the server has recorded it, or fails with Refused or Failed when it answered that it didn't.
	// After any other error nobody knows whether it did.
	Record(ctx context.Context, record Record) error
}

// ErrDismissed is Orders' or Record's error when there is no server that the runner could ever go on with.
var ErrDismissed = errors.New("no server knows this runner any more")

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

// Encode and Decode are for all that a server and a runner send each other. A command or a runtime may write any bytes,
// and text that isn't UTF-8 must not cost the turn its end.
func Encode(v any) ([]byte, error) {
	return json.Marshal(v, jsonv1.FormatDurationAsNano(true), jsontext.AllowInvalidUTF8(true))
}

func Decode(data []byte, v any) error {
	return json.Unmarshal(data, v, jsonv1.FormatDurationAsNano(true))
}
