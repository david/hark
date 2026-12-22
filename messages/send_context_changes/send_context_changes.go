package send_context_changes

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

// File is a watched path as it is now. A file that is missing, unreadable or blank is not Present: it sends nothing,
// and its recorded hash stays, so a file that comes back changed is sent then.
type File struct {
	Present bool
	Text    string
}

// Observer reads what a session's context is now: the files at its watched paths, and the skill catalog a session
// created in its cwd would get.
type Observer struct {
	Read    func(path events.FilePath) File
	Catalog func(cwd events.Dir) []events.CatalogedSkill
}

type Command struct {
	sessionID events.SessionID
	newID     func() (events.MessageID, error)
}

func Parse(sessionID events.SessionID, newID func() (events.MessageID, error)) Command {
	return Command{sessionID, newID}
}

type watched struct {
	path events.FilePath
	hash events.FileHash
}

type facts struct {
	exists, killed, archived bool
	cwd                      events.Dir
	files                    []watched
	catalog                  events.SkillCatalog
}

func sessionContext(id events.SessionID, state *facts) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(s facts, e events.SessionCreated) facts { s.exists, s.cwd = true, e.Cwd; return s }),
		core.On(func(s facts, _ events.SessionKilled) facts { s.killed = true; return s }),
		core.On(func(s facts, _ events.SessionArchived) facts { s.archived = true; return s }),
		core.On(func(s facts, _ events.SessionUnarchived) facts { s.archived = false; return s }),
		core.On(func(s facts, e events.ContextLoaded) facts {
			if files, ok := e.Files.Files(); ok {
				s.files = slices.Clone(s.files)
				for _, file := range files {
					i := slices.IndexFunc(s.files, func(w watched) bool { return w.path == file.Path })
					if i < 0 {
						s.files = append(s.files, watched{file.Path, file.SHA256})
					} else {
						s.files[i].hash = file.SHA256
					}
				}
			}
			if e.Skills.IsCatalog() {
				s.catalog = e.Skills
			}
			return s
		}),
	)
}

type observed struct {
	files   map[events.FilePath]File
	catalog []events.CatalogedSkill
}

// Decide sends a short notice, without the text, for each watched file whose text is not the one recorded, and one when
// the skill catalog changed, as messages from system, and records what they sent, so each change is sent once and a
// session that never reloads isn't told again. Unknown hashes count as
// changed: what such a session saw was never recorded. A file that is no longer UTF-8 text can't be reloaded, so
// the session is told it changed, once, and why it can't be. A skill added with hark skill add is a watched file, so it
// gets the file notice and the catalog notice leaves it out. Each message is followed by the event that says what it told, so a
// client knows it without reading its text.
func Decide(_ core.Actor, command Command, state facts, now observed) ([]core.Event, error) {
	switch {
	case !state.exists:
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	case state.killed:
		return nil, sessions.ErrKilled{SessionID: command.sessionID}
	case state.archived:
		return nil, sessions.ErrArchived{SessionID: command.sessionID}
	}
	system, err := events.ParseSender("system")
	if err != nil {
		return nil, err
	}
	var sent []core.Event
	send := func(text string, link func(events.MessageID) core.Event) error {
		id, err := command.newID()
		if err != nil {
			return err
		}
		message, err := events.ParseMessageText(text)
		if err != nil {
			return err
		}
		sent = append(sent, events.MessageReceived{SessionID: command.sessionID, MessageID: id, From: system, Text: message, Images: events.NoImages()}, link(id))
		return nil
	}
	var changed []events.LoadedFile
	for _, w := range state.files {
		file := now.files[w.path]
		hash := events.HashOf([]byte(file.Text))
		if !file.Present || hash == w.hash {
			continue
		}
		text, content := "File "+w.path.String()+" changed since you loaded it. Before you act on instructions from it, reload it with `hark context add "+w.path.String()+"`.", events.TextContent()
		if !utf8.ValidString(file.Text) {
			text, content = "File "+w.path.String()+" changed, but it is not UTF-8 text, so it can't be shown here.", events.NotTextContent()
		}
		link := func(id events.MessageID) core.Event {
			return events.FileChangeSent{SessionID: command.sessionID, MessageID: id, Path: w.path, Content: content}
		}
		if err := send(text, link); err != nil {
			return nil, err
		}
		changed = append(changed, events.LoadedFile{Path: w.path, SHA256: hash})
	}
	catalog := events.NoSkillCatalog()
	if state.catalog.IsCatalog() {
		notice, told, recorded, err := catalogChanges(state, now.catalog)
		if err != nil {
			return nil, err
		}
		if notice != "" {
			link := func(id events.MessageID) core.Event {
				told.SessionID, told.MessageID = command.sessionID, id
				return told
			}
			if err := send(notice, link); err != nil {
				return nil, err
			}
		}
		if recorded != nil {
			catalog = *recorded
		}
	}
	if len(changed) == 0 && !catalog.IsCatalog() {
		return nil, nil
	}
	files, err := events.NewLoadedFiles(changed)
	if err != nil {
		return nil, err
	}
	return append(sent, events.ContextLoaded{SessionID: command.sessionID, Files: files, Skills: catalog}), nil
}

// catalogChanges reports skills added or removed by name, and a skill changed only when its description did: a body
// edit isn't news to a session that only saw the catalog, and an unknown recorded description can't be compared. A
// skill whose SKILL.md the session loaded is a watched file, so its text is sent instead and it isn't listed. The new
// catalog is recorded whenever anything in it differs, hashes and paths included. It also returns what the notice
// told, without the session and message, which the caller fills in.
func catalogChanges(state facts, now []events.CatalogedSkill) (string, events.CatalogChangeSent, *events.SkillCatalog, error) {
	var told events.CatalogChangeSent
	before, listed := state.catalog.Skills()
	loaded := func(path events.FilePath) bool {
		return slices.ContainsFunc(state.files, func(w watched) bool { return w.path == path })
	}
	var lines []string
	var added, changed, removed []events.SkillName
	differs := !listed || len(before) != len(now)
	for _, skill := range now {
		old, ok := state.catalog.Lookup(skill.Name.String())
		switch {
		case !ok:
			differs = true
			if !loaded(skill.Path) {
				lines = append(lines, "- added "+skill.Name.String()+": "+skill.Description.String())
				added = append(added, skill.Name)
			}
		case old != skill:
			differs = true
			if old.Description.Known() && old.Description != skill.Description && !loaded(skill.Path) {
				lines = append(lines, "- changed "+skill.Name.String()+": "+skill.Description.String())
				changed = append(changed, skill.Name)
			}
		}
	}
	for _, old := range before {
		if !slices.ContainsFunc(now, func(s events.CatalogedSkill) bool { return s.Name == old.Name }) {
			differs = true
			lines = append(lines, "- removed "+old.Name.String())
			removed = append(removed, old.Name)
		}
	}
	if !differs {
		return "", told, nil, nil
	}
	catalog, err := events.NewSkillCatalog(now)
	if err != nil {
		return "", told, nil, err
	}
	if len(lines) == 0 {
		return "", told, &catalog, nil
	}
	for _, list := range []struct {
		names []events.SkillName
		into  *events.SkillNames
	}{{added, &told.Added}, {changed, &told.Changed}, {removed, &told.Removed}} {
		if *list.into, err = events.NewSkillNames(list.names); err != nil {
			return "", told, nil, err
		}
	}
	return "Your skill catalog changed (load a skill with `hark skill add NAME`):\n" + strings.Join(lines, "\n"), told, &catalog, nil
}

var errUnchanged = errors.New("nothing changed")

// Handle reads the session's context as it is now only once its facts are loaded, and appends nothing when nothing
// changed.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command, observer Observer) (int, error) {
	var state facts
	var sent int
	err := core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) {
			now := observed{files: map[events.FilePath]File{}}
			for _, w := range state.files {
				now.files[w.path] = observer.Read(w.path)
			}
			if state.exists && state.catalog.IsCatalog() {
				now.catalog = observer.Catalog(state.cwd)
			}
			decided, err := Decide(actor, command, state, now)
			if err == nil && len(decided) == 0 {
				err = errUnchanged
			}
			sent = 0
			for _, e := range decided {
				if _, ok := e.(events.MessageReceived); ok {
					sent++
				}
			}
			return decided, err
		},
		sessionContext(command.sessionID, &state),
	)
	if errors.Is(err, errUnchanged) {
		return 0, nil
	}
	return sent, err
}
