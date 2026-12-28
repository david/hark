package server

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/messages/send_context_changes"
	"github.com/david/hark/hark-server/internal/prompt"
	"github.com/david/hark/hark-server/internal/sessions/add_context"
	"github.com/david/hark/hark-server/internal/turns/add_skill"
)

type loadedText struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// readContextFile is how every file a session adds is read, hark context add's and hark skill add's alike. A file
// that would be skipped at creation is refused, and so is one that isn't UTF-8 text, which no message can hold.
func readContextFile(path events.FilePath) (events.LoadedFile, loadedText, error) {
	refuse := func(err error) (events.LoadedFile, loadedText, error) {
		return events.LoadedFile{}, loadedText{}, httpError{http.StatusUnprocessableEntity, err}
	}
	data, err := prompt.ReadRegular(path.String())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return events.LoadedFile{}, loadedText{}, httpError{http.StatusNotFound, fmt.Errorf("%s does not exist", path)}
	case errors.Is(err, prompt.ErrNotRegular):
		return refuse(fmt.Errorf("%s is not a regular file", path))
	case err != nil:
		return refuse(fmt.Errorf("%s is unreadable: %w", path, err))
	case strings.TrimSpace(string(data)) == "":
		return refuse(fmt.Errorf("%s is blank", path))
	case !utf8.Valid(data):
		return refuse(fmt.Errorf("%s is not UTF-8 text", path))
	}
	return events.LoadedFile{Path: path, SHA256: events.HashOf(data)}, loadedText{path.String(), string(data)}, nil
}

// contextObserver reads a session's context as it is at the start of each turn, by path, so a file replaced by a
// rename counts as edited. A path that is no longer a regular file is read as missing.
func (cfg Config) contextObserver() send_context_changes.Observer {
	return send_context_changes.Observer{
		Read: func(path events.FilePath) send_context_changes.File {
			data, err := prompt.ReadRegular(path.String())
			if err != nil || strings.TrimSpace(string(data)) == "" {
				return send_context_changes.File{}
			}
			return send_context_changes.File{Present: true, Text: string(data)}
		},
		Catalog: func(cwd events.Dir) []events.CatalogedSkill {
			loaded := prompt.Resolve(cfg.Home, cwd.String(), cfg.ContextFiles, cfg.ContextSkills, cfg.ContextCeiling)
			_, skills, err := loadedContext(prompt.Loaded{Skills: loaded.Skills})
			if err != nil {
				cfg.Log.Warn("reading a session's skill catalog failed", "cwd", cwd, "err", err)
				return nil
			}
			return skills
		},
	}
}

func (a *handlers) addContext(w http.ResponseWriter, r *http.Request, c caller) error {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	path, err := events.ParseFilePath(body.Path)
	if err != nil {
		return badRequest(err)
	}
	file, text, err := readContextFile(path)
	if err != nil {
		return err
	}
	if session, ok := c.spawner.Session(); ok {
		if err := add_context.Handle(r.Context(), a.store, c.actor, c.client, add_context.Parse(session, file)); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, text)
	return nil
}

func (a *handlers) addSkill(w http.ResponseWriter, r *http.Request, c caller) error {
	var body struct {
		Cwd        string `json:"cwd"`
		ToolCallID string `json:"toolCallId"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	name := r.PathValue("name")
	var text loadedText
	load := func(path events.FilePath) (events.LoadedFile, error) {
		var file events.LoadedFile
		var err error
		file, text, err = readContextFile(path)
		return file, err
	}
	session, ok := c.spawner.Session()
	if !ok {
		path, err := a.skillIn(body.Cwd, name)
		if err != nil {
			return err
		}
		if _, err := load(path); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, text)
		return nil
	}
	command, err := add_skill.Parse(session, body.ToolCallID, name)
	if err != nil {
		return badRequest(err)
	}
	if _, err := add_skill.Handle(r.Context(), a.store, c.actor, c.client, command, a.skillsPath, load); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, text)
	return nil
}

// skillsPath is the skills a new session in cwd would be shown, found the same way, read afresh on every call.
func (a *handlers) skillsPath(cwd events.Dir) ([]events.CatalogedSkill, error) {
	_, skills, err := loadedContext(prompt.Loaded{Skills: a.resolveContext(cwd).Skills})
	return skills, err
}

func (a *handlers) skillIn(raw, name string) (events.FilePath, error) {
	if raw == "" {
		raw = a.cfg.Home
	}
	cwd, err := events.ParseDir(raw)
	if err != nil {
		return events.FilePath{}, badRequest(err)
	}
	skills, err := a.skillsPath(cwd)
	if err != nil {
		return events.FilePath{}, err
	}
	skill, err := add_skill.Find(skills, name)
	return skill.Path, err
}

func loadedContext(loaded prompt.Loaded) ([]events.LoadedFile, []events.CatalogedSkill, error) {
	var files []events.LoadedFile
	for _, file := range loaded.Files {
		path, err := events.ParseFilePath(file.Path)
		if err != nil {
			return nil, nil, err
		}
		hash, err := events.ParseFileHash(file.SHA256)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, events.LoadedFile{Path: path, SHA256: hash})
	}
	var skills []events.CatalogedSkill
	for _, skill := range loaded.Skills {
		name, err := events.ParseSkillName(skill.Name)
		if err != nil {
			return nil, nil, err
		}
		path, err := events.ParseFilePath(skill.Path)
		if err != nil {
			return nil, nil, err
		}
		hash, err := events.ParseFileHash(skill.SHA256)
		if err != nil {
			return nil, nil, err
		}
		description, err := events.ParseSkillDescription(skill.Description)
		if err != nil {
			return nil, nil, err
		}
		skills = append(skills, events.CatalogedSkill{Name: name, Description: description, Path: path, SHA256: hash})
	}
	return files, skills, nil
}
