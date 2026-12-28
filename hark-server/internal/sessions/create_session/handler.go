package create_session

import (
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var ErrSessionExists = errors.New("the session already exists")

func sessionExists(id events.SessionID, exists *bool) core.Fact {
	return core.NewFact(exists, []core.Tag{id.Tag()},
		core.On(func(bool, events.SessionCreated) bool { return true }),
	)
}

type creatorState struct {
	killed, archived bool
}

func creatorStatus(id events.SessionID, creator *creatorState) core.Fact {
	return core.NewFact(creator, []core.Tag{id.Tag()},
		core.On(func(s creatorState, _ events.SessionKilled) creatorState { s.killed = true; return s }),
		core.On(func(s creatorState, _ events.SessionArchived) creatorState { s.archived = true; return s }),
		core.On(func(s creatorState, _ events.SessionUnarchived) creatorState { s.archived = false; return s }),
	)
}

type facts struct {
	exists  bool
	creator creatorState
}

func Decide(_ core.Actor, command Command, state facts) ([]core.Event, error) {
	if state.exists {
		return nil, ErrSessionExists
	}
	// A killed or archived session's token is revoked only when the manager reacts, so its call can still land after.
	if creator, ok := command.creator.Session(); ok && state.creator.killed {
		return nil, sessions.ErrKilled{SessionID: creator}
	}
	if creator, ok := command.creator.Session(); ok && state.creator.archived {
		return nil, sessions.ErrArchived{SessionID: creator}
	}
	created := []core.Event{events.SessionCreated{
		SessionID:    command.sessionID,
		Runtime:      command.runtime,
		Model:        command.model,
		Effort:       command.effort,
		Cwd:          command.cwd,
		SystemPrompt: command.systemPrompt,
		SpawnedBy:    command.spawner,
		ForkedFrom:   events.NotForked(),
	}}
	if command.title != nil {
		created = append(created, events.SessionTitled{SessionID: command.sessionID, Title: *command.title})
	}
	if parent, ok := command.spawner.Session(); ok {
		created = append(created, events.Subscribed{SessionID: command.sessionID, Subscriber: parent, Events: events.DefaultSubscribedEvents()})
	}
	created = append(created, events.ContextLoaded{SessionID: command.sessionID, Files: command.files, Skills: command.skills})
	if command.script != nil {
		created = append(created, events.ScriptAttached{SessionID: command.sessionID, Script: *command.script})
	}
	return created, nil
}
