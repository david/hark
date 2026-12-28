package runner

import (
	"context"
	"errors"

	"github.com/david/hark/hark-runner/protocol"
)

type Runtime interface {
	Open(ctx context.Context, spec protocol.Session, host Host) (Session, error)
}

// Host is what a runtime needs of hark.
type Host interface {
	// Bash is hark's single tool. Its error is hark's own failure, never the command's.
	Bash(ctx context.Context, call protocol.BashCall) (protocol.BashResult, error)
	// Started tells of the process group of each process that the runtime starts for the session, before the runtime waits
	// for it.
	Started(group int)
}

type Session interface {
	// Turn's channel carries the turn's events and is closed after one turn-result, or early when ctx ends,
	// and only after every Host.Bash call the turn made has returned.
	Turn(ctx context.Context, in protocol.TurnInput) (<-chan Event, error)
	// Interrupt asks the running turn to stop soon; the turn still ends with a turn-result.
	Interrupt(ctx context.Context) error
	Close() error
}

// ErrClosed is Turn's error for a Session that can run no more turns, such as one whose runtime process stopped.
// The caller opens a new Session, with a fresh Resume.
var ErrClosed = errors.New("the runtime session is closed")

const (
	TextDelta        = "text-delta"
	BlockEnded       = "block-ended"
	MessageCompleted = "message-completed"
	TurnResult       = "turn-result"
	SessionBound     = "runtime-session-bound"
	RateLimit        = "rate-limit"
	ContextWindow    = "context-window"
)

const (
	KindText     = "text"
	KindThinking = "thinking"
)

// Event is one of the types above. CallID is the runtime's own key for one model call; the runner maps it to a hark message.
// Received, in a turn-result, says that the model's side wrote the result, so it has the turn's messages; a result the
// runtime makes up itself, as when its process never started, leaves it false. RuntimeCostUSD is the runtime session's
// running total, and TurnCostUSD what the turn itself cost; nil when not given. CopyOf, in a runtime-session-bound, is
// the runtime session that was copied, if any.
type Event struct {
	Type                 string
	CallID               string
	Kind                 string
	Text                 string
	RuntimeMessageID     string
	Model                string
	StopReason           string
	RuntimeSessionID     string
	Start                string
	CopyOf               string
	RateLimits           []protocol.RateLimitWindow
	ContextWindow        int64
	Errors               []string
	Usage                protocol.Usage
	RuntimeCostUSD       *float64
	TurnCostUSD          *float64
	RuntimeAPIDurationMs *int64
	Received             bool
}
