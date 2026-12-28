package storetest

import (
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

func Must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func SessionCreated(id string) events.SessionCreated {
	return events.SessionCreated{
		SessionID:    Must(events.ParseSessionID(id)),
		Runtime:      Must(events.ParseRuntimeName("scripted")),
		Model:        Must(events.ParseModelName("scripted")),
		Effort:       events.DefaultEffort(),
		Cwd:          Must(events.ParseDir("/w")),
		SystemPrompt: Must(events.ParseSystemPrompt("Use hark.")),
		SpawnedBy:    events.NoSpawner(),
		ForkedFrom:   events.NotForked(),
	}
}

func SessionForked(id string, from events.SessionID, position int64) events.SessionCreated {
	created := SessionCreated(id)
	created.ForkedFrom = Must(events.ForkedAt(from, position))
	return created
}

func MessageReceived(session events.SessionID, message events.MessageID, text string) events.MessageReceived {
	return events.MessageReceived{SessionID: session, MessageID: message, From: Must(events.ParseSender("user")), Text: Must(events.ParseMessageText(text)), Images: events.NoImages()}
}

// Turn is a whole turn that started with the messages.
func Turn(session events.SessionID, turn events.TurnID, messages ...events.MessageID) []core.Event {
	return []core.Event{
		events.TurnStarted{SessionID: session, TurnID: turn, MessageIDs: Must(events.NewMessageIDList(messages))},
		TurnEnded(session, turn),
	}
}

func TurnEnded(session events.SessionID, turn events.TurnID) events.TurnEnded {
	return events.TurnEnded{
		SessionID:            session,
		TurnID:               turn,
		Reason:               events.TurnCompleted,
		Errors:               Must(events.NewErrorList()),
		StopReason:           events.NoStopReason(),
		Usage:                events.NoUsage(),
		ContextTokens:        Must(events.NewCount(0)),
		RuntimeCostUSD:       events.NoRuntimeCost(),
		CostUSD:              Must(events.NewCostUSD(0)),
		DurationMs:           Must(events.NewCount(0)),
		RuntimeAPIDurationMs: events.NoRuntimeDuration(),
		APIDurationMs:        Must(events.NewCount(0)),
		Prompt:               events.PromptReceived,
	}
}

// HandedOver is a context replaced with a runtime session.
func HandedOver(session events.SessionID, upTo int64, id string) events.ContextReplaced {
	replaced := ContextReplaced(session, upTo, "unused")
	replaced.Content = events.ReplacedWithRuntimeSession(Must(events.ParseRuntimeSessionID(id)))
	return replaced
}

func ContextReplaced(session events.SessionID, upTo int64, text string) events.ContextReplaced {
	return events.ContextReplaced{
		SessionID: session,
		UpTo:      Must(events.NewLogPosition(upTo)),
		Content:   events.ReplacedWithText(Must(events.ParseReplacementText(text))),
		Usage:     events.UnknownReplacementUsage(),
		CostUSD:   events.UnknownReplacementCost(),
	}
}
