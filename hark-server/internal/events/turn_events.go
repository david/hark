package events

import "github.com/david/hark/hark-server/internal/core"

type ScriptAttached struct {
	SessionID SessionID `json:"sessionId"`
	Script    Script    `json:"script"`
}

func (ScriptAttached) Type() string {
	return "script-attached.v1"
}

func (e ScriptAttached) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}

type TurnStarted struct {
	SessionID  SessionID     `json:"sessionId"`
	TurnID     TurnID        `json:"turnId"`
	MessageIDs MessageIDList `json:"messageIds"`
}

func (TurnStarted) Type() string {
	return "turn-started.v1"
}

func (e TurnStarted) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag()}
}

type AssistantTextAppended struct {
	SessionID SessionID `json:"sessionId"`
	TurnID    TurnID    `json:"turnId"`
	MessageID MessageID `json:"messageId"`
	Text      TextPiece `json:"text"`
}

func (AssistantTextAppended) Type() string {
	return "assistant-text-appended.v1"
}

func (e AssistantTextAppended) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag(), e.MessageID.Tag()}
}

type AssistantThinkingAppended struct {
	SessionID SessionID `json:"sessionId"`
	TurnID    TurnID    `json:"turnId"`
	MessageID MessageID `json:"messageId"`
	Text      TextPiece `json:"text"`
}

func (AssistantThinkingAppended) Type() string {
	return "assistant-thinking-appended.v1"
}

func (e AssistantThinkingAppended) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag(), e.MessageID.Tag()}
}

type AssistantMessageCompleted struct {
	SessionID        SessionID        `json:"sessionId"`
	TurnID           TurnID           `json:"turnId"`
	MessageID        MessageID        `json:"messageId"`
	RuntimeMessageID RuntimeMessageID `json:"runtimeMessageId"`
	Model            ModelName        `json:"model"`
	Usage            Usage            `json:"usage"`
	StopReason       StopReason       `json:"stopReason"`
}

func (AssistantMessageCompleted) Type() string {
	return "assistant-message-completed.v1"
}

func (e AssistantMessageCompleted) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag(), e.MessageID.Tag()}
}

// TurnEnded's runtime totals are the runtime's own running totals, the facts; costUsd and apiDurationMs are this turn's share, derived from them.
type TurnEnded struct {
	SessionID            SessionID       `json:"sessionId"`
	TurnID               TurnID          `json:"turnId"`
	Reason               TurnEndReason   `json:"reason"`
	Errors               ErrorList       `json:"errors"`
	StopReason           StopReason      `json:"stopReason"`
	Usage                Usage           `json:"usage"`
	ContextTokens        Count           `json:"contextTokens"`
	RuntimeCostUSD       RuntimeCost     `json:"runtimeCostUsd"`
	CostUSD              CostUSD         `json:"costUsd"`
	DurationMs           Count           `json:"durationMs"`
	RuntimeAPIDurationMs RuntimeDuration `json:"runtimeApiDurationMs"`
	APIDurationMs        Count           `json:"apiDurationMs"`
	Prompt               PromptReceipt   `json:"prompt"`
}

func (TurnEnded) Type() string {
	return "turn-ended.v1"
}

func (e TurnEnded) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag()}
}
