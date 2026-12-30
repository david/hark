package api

import "encoding/json/jsontext"

// Event is one of the log, or a transient one, which the server doesn't store: that has no position, 0 here.
type Event struct {
	Position   int64          `json:"position"`
	Type       string         `json:"type"`
	Data       jsontext.Value `json:"data"`
	Metadata   jsontext.Value `json:"metadata"`
	RecordedAt string         `json:"recordedAt"`
}

// Metadata is that of every event. Actor is "user", "system" or "session:ID", and Client what the actor called itself in
// HeaderClient, else "none".
type Metadata struct {
	Actor  string `json:"actor"`
	Client string `json:"client"`
}

// The types of the events, without the version that ends them in Event.Type, as in "session-created.v1". An event that a
// client made has a type of its own, which starts with "client:" and has no version.
const (
	EventSessionCreated            = "session-created"
	EventSessionTitled             = "session-titled"
	EventSessionKilled             = "session-killed"
	EventSessionArchived           = "session-archived"
	EventSessionUnarchived         = "session-unarchived"
	EventScriptAttached            = "script-attached"
	EventSubscribed                = "subscribed"
	EventUnsubscribed              = "unsubscribed"
	EventMessageReceived           = "message-received"
	EventTurnStarted               = "turn-started"
	EventRuntimeSessionBound       = "runtime-session-bound"
	EventContextReplaced           = "context-replaced"
	EventRunRequested              = "run-requested"
	EventRunStarted                = "run-started"
	EventRunEnded                  = "run-ended"
	EventContextWindowReported     = "context-window-reported"
	EventAssistantTextAppended     = "assistant-text-appended"
	EventAssistantThinkingAppended = "assistant-thinking-appended"
	EventAssistantMessageCompleted = "assistant-message-completed"
	EventToolCallRequested         = "tool-call-requested"
	EventToolCallCompleted         = "tool-call-completed"
	EventTurnEnded                 = "turn-ended"
	EventRateLimitObserved         = "rate-limit-observed"
	EventContextLoaded             = "context-loaded"
	EventSkillAdded                = "skill-added"
	EventFileChangeSent            = "file-change-sent"
	EventCatalogChangeSent         = "catalog-change-sent"
)

// OfSession is what the data of every event has. The types below are the data of one type of event each, with the fields
// that clients read.
type OfSession struct {
	SessionID string `json:"sessionId"`
}

type SessionCreated struct {
	SessionID  string        `json:"sessionId"`
	Cwd        string        `json:"cwd"`
	SpawnedBy  string        `json:"spawnedBy"`
	ForkedFrom Or[ForkPoint] `json:"forkedFrom"`
}

// ForkPoint is the session that a fork was made from.
type ForkPoint struct {
	SessionID string `json:"sessionId"`
}

type SessionTitled struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// MessageReceived is from "user", "system", "session:ID" or "schedule:NAME:WHY".
type MessageReceived struct {
	SessionID string          `json:"sessionId"`
	MessageID string          `json:"messageId"`
	From      string          `json:"from"`
	Text      string          `json:"text"`
	Images    []ReceivedImage `json:"images"`
}

// ReceivedImage is a reference to an image that a message carries. GET /images/{id} has its bytes.
type ReceivedImage struct {
	Number     int            `json:"number"`
	ID         string         `json:"id"`
	Dimensions Or[Dimensions] `json:"dimensions"`
}

// Dimensions are in pixels.
type Dimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type TurnStarted struct {
	SessionID  string   `json:"sessionId"`
	MessageIDs []string `json:"messageIds"`
}

// TurnEnded has the reason "completed", "interrupted" or "error".
type TurnEnded struct {
	SessionID     string   `json:"sessionId"`
	Reason        string   `json:"reason"`
	Errors        []string `json:"errors"`
	Usage         Usage    `json:"usage"`
	ContextTokens int64    `json:"contextTokens"`
}

type Usage struct {
	InputTokens         int64 `json:"inputTokens"`
	OutputTokens        int64 `json:"outputTokens"`
	CacheCreationTokens int64 `json:"cacheCreationTokens"`
}

type AssistantTextAppended struct {
	MessageID string `json:"messageId"`
	Text      string `json:"text"`
}

type ToolCallRequested struct {
	ToolCallID  string            `json:"toolCallId"`
	Command     string            `json:"command"`
	Description string            `json:"description"`
	Env         map[string]string `json:"env"`
	Stdin       string            `json:"stdin"`
}

type ToolCallCompleted struct {
	ToolCallID string `json:"toolCallId"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
}

type RunRequested struct {
	RunID   string   `json:"runId"`
	Command []string `json:"command"`
}

type RunStarted struct {
	RunID string `json:"runId"`
}

// RunEnded has an ExitCode, or an Error that says why there is none. That is "none" otherwise.
type RunEnded struct {
	RunID    string  `json:"runId"`
	ExitCode Or[int] `json:"exitCode"`
	Error    string  `json:"error"`
	Stderr   string  `json:"stderr"`
}

type ContextReplaced struct {
	Content ReplacementContent `json:"content"`
}

// ReplacementContent has no RuntimeSessionID when the context was replaced with a text.
type ReplacementContent struct {
	RuntimeSessionID string `json:"runtimeSessionId"`
}

type ContextWindowReported struct {
	ContextWindow int64 `json:"contextWindow"`
}

type SkillAdded struct {
	Skill string `json:"skill"`
	Path  string `json:"path"`
}

// FileChangeSent has the content "text", or "not-text" for a file that isn't UTF-8 text any more.
type FileChangeSent struct {
	MessageID string `json:"messageId"`
	Path      string `json:"path"`
	Content   string `json:"content"`
}

// CatalogChangeSent has the names of skills.
type CatalogChangeSent struct {
	MessageID string   `json:"messageId"`
	Added     []string `json:"added"`
	Changed   []string `json:"changed"`
	Removed   []string `json:"removed"`
}
