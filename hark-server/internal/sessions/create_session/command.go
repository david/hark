package create_session

import (
	"context"
	"errors"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

type Command struct {
	sessionID    events.SessionID
	runtime      events.RuntimeName
	model        events.ModelName
	effort       events.Effort
	cwd          events.Dir
	systemPrompt events.SystemPrompt
	script       *events.Script
	title        *events.SessionTitle
	creator      events.Spawner
	spawner      events.Spawner
	files        events.LoadedFiles
	skills       events.SkillCatalog
}

func Parse(sessionID, runtime, model, effort, cwd, systemPrompt, script, title string, creator events.Spawner, noParent bool, files []events.LoadedFile, skills []events.CatalogedSkill) (Command, error) {
	command := Command{creator: creator, spawner: creator}
	if noParent {
		command.spawner = events.NoSpawner()
	}
	var err error
	if command.sessionID, err = events.ParseSessionID(sessionID); err != nil {
		return Command{}, err
	}
	if command.runtime, err = events.ParseRuntimeName(runtime); err != nil {
		return Command{}, err
	}
	if command.model, err = events.ParseModelName(model); err != nil {
		return Command{}, err
	}
	if command.effort, err = events.ParseEffort(effort); err != nil {
		return Command{}, err
	}
	if command.cwd, err = events.ParseDir(cwd); err != nil {
		return Command{}, err
	}
	if command.systemPrompt, err = events.ParseSystemPrompt(systemPrompt); err != nil {
		return Command{}, err
	}
	if command.files, err = events.NewLoadedFiles(files); err != nil {
		return Command{}, err
	}
	if command.skills, err = events.NewSkillCatalog(skills); err != nil {
		return Command{}, err
	}
	if title != "" {
		parsed, err := events.ParseSessionTitle(title)
		if err != nil {
			return Command{}, err
		}
		command.title = &parsed
	}
	if script != "" {
		parsed, err := events.ParseScript(script)
		if err != nil {
			return Command{}, err
		}
		command.script = &parsed
	}
	return command, nil
}

// Handle retries a conflict: a kill or archive of the creator may land between the read and the append, and the retry sees it.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	for {
		err := handle(ctx, store, actor, client, command)
		if !errors.Is(err, core.ErrConflict) {
			return err
		}
	}
}

func handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var state facts
	loaded := []core.Fact{sessionExists(command.sessionID, &state.exists)}
	if creator, ok := command.creator.Session(); ok {
		loaded = append(loaded, creatorStatus(creator, &state.creator))
	}
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, state) },
		loaded...,
	)
}
