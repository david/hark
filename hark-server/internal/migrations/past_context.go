package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pressly/goose/v3"
)

// pastContext gives every session created before context-loaded one, worked out from the system prompt stored in its
// session-created, and fills in the instruction files of those 00005 made from skills-cataloged. The prompt never
// held a file's hash, and it is parsed only where nothing else could have made the same text, so anything less certain
// is "unknown".
func pastContext(now func() time.Time) *goose.Migration {
	return goose.NewGoMigration(6, &goose.GoFunc{RunTx: func(ctx context.Context, tx *sql.Tx) error {
		return addPastContext(ctx, tx, func() string { return now().UTC().Format("2006-01-02T15:04:05.000Z") })
	}}, nil)
}

type pastSession struct {
	SessionID    string `json:"sessionId"`
	Cwd          string `json:"cwd"`
	SystemPrompt string `json:"systemPrompt"`
}

type loadedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type catalogedSkill struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func addPastContext(ctx context.Context, tx *sql.Tx, recordedAt func() string) error {
	loaded := map[string]int64{}
	unknownFiles := map[string]bool{}
	rows, err := tx.QueryContext(ctx, `select position, json_extract(cast(data as text), '$.sessionId'), json_type(cast(data as text), '$.files') = 'text' from events where type = 'context-loaded.v1'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var position int64
		var session string
		var unknown bool
		if err := rows.Scan(&position, &session, &unknown); err != nil {
			rows.Close()
			return err
		}
		if _, ok := loaded[session]; !ok {
			loaded[session] = position
			unknownFiles[session] = unknown
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var sessions []pastSession
	rows, err = tx.QueryContext(ctx, `select data from events where type = 'session-created.v1' order by position`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			rows.Close()
			return err
		}
		var s pastSession
		if err := json.Unmarshal(data, &s); err != nil {
			rows.Close()
			return err
		}
		sessions = append(sessions, s)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	at := ""
	for _, s := range sessions {
		position, ok := loaded[s.SessionID]
		switch {
		case ok && unknownFiles[s.SessionID]:
			files, ok := parseInstructionFiles(s.SystemPrompt, s.Cwd)
			if !ok {
				continue
			}
			value, err := json.Marshal(files)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `update events set data = cast(json_set(cast(data as text), '$.files', json(?)) as blob) where position = ?`, string(value), position); err != nil {
				return err
			}
		case !ok:
			if at == "" {
				at = recordedAt()
			}
			if err := insertPastContext(ctx, tx, s, at); err != nil {
				return err
			}
		}
	}
	return nil
}

func insertPastContext(ctx context.Context, tx *sql.Tx, s pastSession, recordedAt string) error {
	event := struct {
		SessionID string `json:"sessionId"`
		Files     any    `json:"files"`
		Skills    any    `json:"skills"`
	}{s.SessionID, "unknown", "unknown"}
	if files, ok := parseInstructionFiles(s.SystemPrompt, s.Cwd); ok {
		event.Files = files
	}
	if skills, ok := parsePastSkills(s.SystemPrompt); ok {
		event.Skills = skills
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	var position int64
	err = tx.QueryRowContext(ctx, `insert into events (type, data, metadata, recorded_at) values ('context-loaded.v1', cast(? as blob), cast(? as blob), ?) returning position`,
		string(data), `{"actor":"system","client":"none"}`, recordedAt).Scan(&position)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `insert into event_tags (tag, position) values (?, ?)`, "session:"+s.SessionID, position)
	return err
}

const instructionsHeader = "Instructions from "

// parseInstructionFiles reads back the paths of the "Instructions from PATH:" sections. Each header must stand alone
// between blank lines and name a clean absolute path; after the first, which may be $HOME, each must be in a directory
// of the session's cwd or above it, outermost first, as hark loads them. A file's own text could hold such a line, so
// one that breaks these rules makes the list unknown rather than a guess.
func parseInstructionFiles(prompt, cwd string) ([]loadedFile, bool) {
	files := []loadedFile{}
	lines := strings.Split(prompt, "\n")
	depth := -1
	var first string
	for i, line := range lines {
		if !strings.HasPrefix(line, instructionsHeader) {
			continue
		}
		path, ok := strings.CutSuffix(strings.TrimPrefix(line, instructionsHeader), ":")
		if !ok || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
			return nil, false
		}
		if i > 0 && lines[i-1] != "" || i+2 >= len(lines) || lines[i+1] != "" || strings.TrimSpace(lines[i+2]) == "" {
			return nil, false
		}
		if slices.ContainsFunc(files, func(f loadedFile) bool { return f.Path == path }) {
			return nil, false
		}
		dir := filepath.Dir(path)
		if len(files) == 0 {
			first = dir
		} else {
			at := chainDepth(cwd, dir)
			if dir == first || at <= depth {
				return nil, false
			}
			depth = at
		}
		files = append(files, loadedFile{path, "unknown"})
	}
	return files, true
}

// chainDepth is how many directories dir is above cwd's root, or -1 when dir is not cwd or above it.
func chainDepth(cwd, dir string) int {
	cwd = filepath.Clean(cwd)
	if cwd != dir && !strings.HasPrefix(cwd, strings.TrimSuffix(dir, "/")+"/") {
		return -1
	}
	if dir == "/" {
		return 0
	}
	return strings.Count(dir, "/")
}

const pastSkillsHeader = "Skills (read a skill's SKILL.md with cat when its description matches the task):"

// parsePastSkills reads the skill list of a session made before skills-cataloged, one "- NAME: DESCRIPTION (PATH)"
// line each. A NAME holding ": " couldn't be told from its description, so a line is read only when its first ": " is
// its only one or NAME is the skill's folder name. A session whose prompt has no list had no skills; one with a later
// list, which has no paths, or more than one, is unknown.
func parsePastSkills(prompt string) ([]catalogedSkill, bool) {
	skills := []catalogedSkill{}
	if strings.Contains(prompt, "Skills (when a skill's description matches the task") {
		return nil, false
	}
	switch strings.Count(prompt, pastSkillsHeader) {
	case 0:
		return skills, true
	case 1:
	default:
		return nil, false
	}
	lines := strings.Split(prompt, "\n")
	start := slices.Index(lines, pastSkillsHeader)
	if start < 0 || start > 0 && lines[start-1] != "" {
		return nil, false
	}
	for _, line := range lines[start+1:] {
		if line == "" {
			break
		}
		entry, ok := strings.CutPrefix(line, "- ")
		if !ok || !strings.HasSuffix(entry, "/SKILL.md)") {
			return nil, false
		}
		open := strings.LastIndex(entry, " (/")
		if open < 0 {
			return nil, false
		}
		path := entry[open+2 : len(entry)-1]
		head := entry[:open]
		name, _, ok := strings.Cut(head, ": ")
		folder := filepath.Base(filepath.Dir(path))
		switch {
		case !ok, strings.TrimSpace(name) == "", strings.ContainsFunc(name, unicode.IsControl):
			return nil, false
		case filepath.Clean(path) != path || strings.ContainsRune(path, 0):
			return nil, false
		case strings.Count(head, ": ") > 1 && name != folder:
			return nil, false
		case slices.ContainsFunc(skills, func(s catalogedSkill) bool { return s.Name == name }):
			return nil, false
		}
		skills = append(skills, catalogedSkill{name, path, "unknown"})
	}
	if len(skills) == 0 {
		return nil, false
	}
	return skills, true
}
