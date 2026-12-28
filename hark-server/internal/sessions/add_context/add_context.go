package add_context

import (
	"context"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	sessionID events.SessionID
	file      events.LoadedFile
}

func Parse(sessionID events.SessionID, file events.LoadedFile) Command {
	return Command{sessionID, file}
}

type session struct {
	exists, killed bool
}

func sessionState(id events.SessionID, state *session) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(s session, _ events.SessionCreated) session { s.exists = true; return s }),
		core.On(func(s session, _ events.SessionKilled) session { s.killed = true; return s }),
	)
}

// Loaded is the record of one file a session added; it lists no skills, so the session's catalog stays as it was.
func Loaded(sessionID events.SessionID, file events.LoadedFile) (events.ContextLoaded, error) {
	files, err := events.NewLoadedFiles([]events.LoadedFile{file})
	if err != nil {
		return events.ContextLoaded{}, err
	}
	return events.ContextLoaded{SessionID: sessionID, Files: files, Skills: events.NoSkillCatalog()}, nil
}

func Decide(_ core.Actor, command Command, state session) ([]core.Event, error) {
	switch {
	case !state.exists:
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	case state.killed:
		return nil, sessions.ErrKilled{SessionID: command.sessionID}
	}
	loaded, err := Loaded(command.sessionID, command.file)
	if err != nil {
		return nil, err
	}
	return []core.Event{loaded}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var state session
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, state) },
		sessionState(command.sessionID, &state),
	)
}
