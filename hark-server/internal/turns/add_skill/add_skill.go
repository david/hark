package add_skill

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions/add_context"
)

var (
	ErrUnknownCall  = errors.New("HARK_TOOL_CALL_ID names no bash call of this session")
	ErrCallFinished = errors.New("HARK_TOOL_CALL_ID names a bash call that already completed")
)

type ErrUnknownSkill struct {
	Name    string
	Known   []string
	Removed bool
}

func (e ErrUnknownSkill) Error() string {
	known := "there are no skills"
	if len(e.Known) > 0 {
		known = "skills: " + strings.Join(e.Known, ", ")
	}
	switch {
	case e.Removed:
		return fmt.Sprintf("no skill %q: it was removed or renamed since this session started (%s)", e.Name, known)
	case len(e.Known) == 0:
		return fmt.Sprintf("no skill %q: %s", e.Name, known)
	}
	return fmt.Sprintf("no skill %q (%s)", e.Name, known)
}

// Find looks a skill up on a skills path, as a new session's catalog would list it.
func Find(skills []events.CatalogedSkill, name string) (events.CatalogedSkill, error) {
	var known []string
	for _, skill := range skills {
		if skill.Name.String() == name {
			return skill, nil
		}
		known = append(known, skill.Name.String())
	}
	return events.CatalogedSkill{}, ErrUnknownSkill{Name: name, Known: known}
}

type Command struct {
	sessionID  events.SessionID
	toolCallID events.ToolCallID
	name       string
}

func Parse(sessionID events.SessionID, toolCallID, name string) (Command, error) {
	if toolCallID == "" {
		return Command{}, errors.New("HARK_TOOL_CALL_ID is not set: a session adds a skill from its bash")
	}
	id, err := events.ParseToolCallID(toolCallID)
	if err != nil {
		return Command{}, fmt.Errorf("HARK_TOOL_CALL_ID: %w", err)
	}
	return Command{sessionID, id, name}, nil
}

type call struct {
	session              events.SessionID
	turn                 events.TurnID
	requested, completed bool
}

type facts struct {
	cwd     events.Dir
	catalog events.SkillCatalog
	call    call
}

func sessionFacts(id events.SessionID, state *facts) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(s facts, e events.SessionCreated) facts { s.cwd = e.Cwd; return s }),
		core.On(func(s facts, e events.ContextLoaded) facts {
			if e.Skills.IsCatalog() {
				s.catalog = e.Skills
			}
			return s
		}),
	)
}

func callState(id events.ToolCallID, state *call) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(c call, e events.ToolCallRequested) call {
			c.session, c.turn, c.requested = e.SessionID, e.TurnID, true
			return c
		}),
		core.On(func(c call, _ events.ToolCallCompleted) call { c.completed = true; return c }),
	)
}

// Decide looks the skill up on the session's skills path as it is now, not in the catalog the session was shown: a
// skill added or renamed since loads by its new name. The recorded catalog only tells a name that was removed or
// renamed from one that never existed.
func Decide(_ core.Actor, command Command, state facts, onPath []events.CatalogedSkill) (events.SkillAdded, error) {
	if err := callError(command, state); err != nil {
		return events.SkillAdded{}, err
	}
	skill, err := Find(onPath, command.name)
	if unknown, ok := errors.AsType[ErrUnknownSkill](err); ok {
		_, unknown.Removed = state.catalog.Lookup(command.name)
		return events.SkillAdded{}, unknown
	}
	if err != nil {
		return events.SkillAdded{}, err
	}
	return events.SkillAdded{
		SessionID:  command.sessionID,
		TurnID:     state.call.turn,
		ToolCallID: command.toolCallID,
		Skill:      skill.Name,
		Path:       skill.Path,
	}, nil
}

func callError(command Command, state facts) error {
	switch {
	case !state.call.requested || state.call.session != command.sessionID:
		return ErrUnknownCall
	case state.call.completed:
		return ErrCallFinished
	}
	return nil
}

// Handle searches the session's skills path, from the cwd it was created in, only once its facts are loaded, and
// records the skill only once load has read its file, so a skill that can't be read records nothing. The file is
// recorded as hark context add records one.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command, skillsPath func(cwd events.Dir) ([]events.CatalogedSkill, error), load func(events.FilePath) (events.LoadedFile, error)) (events.SkillAdded, error) {
	var state facts
	var added events.SkillAdded
	err := core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			if err := callError(command, state); err != nil {
				return nil, err
			}
			onPath, err := skillsPath(state.cwd)
			if err != nil {
				return nil, err
			}
			if added, err = Decide(actor, command, state, onPath); err != nil {
				return nil, err
			}
			file, err := load(added.Path)
			if err != nil {
				return nil, err
			}
			loaded, err := add_context.Loaded(command.sessionID, file)
			if err != nil {
				return nil, err
			}
			return []core.Event{added, loaded}, nil
		},
		sessionFacts(command.sessionID, &state),
		callState(command.toolCallID, &state.call),
	)
	return added, err
}
