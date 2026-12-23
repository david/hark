package storetest

import "hark/events"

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
