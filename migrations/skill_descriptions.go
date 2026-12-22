package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/pressly/goose/v3"
)

// skillDescriptions gives every cataloged skill in context-loaded a description. A session's first catalog is the one
// its system prompt shows, so its descriptions are read back from the prompt's skill list where each line names the
// cataloged skill it should, in order; any other is "unknown", as is every later catalog, recorded at a turn start
// with no text to read back.
func skillDescriptions() *goose.Migration {
	return goose.NewGoMigration(8, &goose.GoFunc{RunTx: addSkillDescriptions}, nil)
}

type describedSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	SHA256      string `json:"sha256"`
}

func addSkillDescriptions(ctx context.Context, tx *sql.Tx) error {
	prompts := map[string]string{}
	rows, err := tx.QueryContext(ctx, `select json_extract(cast(data as text), '$.sessionId'), json_extract(cast(data as text), '$.systemPrompt') from events where type = 'session-created.v1'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var session, prompt string
		if err := rows.Scan(&session, &prompt); err != nil {
			rows.Close()
			return err
		}
		prompts[session] = prompt
	}
	if err := rows.Close(); err != nil {
		return err
	}
	type catalog struct {
		position int64
		session  string
		skills   []describedSkill
	}
	var catalogs []catalog
	rows, err = tx.QueryContext(ctx, `select position, json_extract(cast(data as text), '$.sessionId'), json_extract(cast(data as text), '$.skills') from events where type = 'context-loaded.v1' and json_type(cast(data as text), '$.skills') = 'array' order by position`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c catalog
		var skills string
		if err := rows.Scan(&c.position, &c.session, &skills); err != nil {
			rows.Close()
			return err
		}
		if err := json.Unmarshal([]byte(skills), &c.skills); err != nil {
			rows.Close()
			return err
		}
		catalogs = append(catalogs, c)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	shown := map[string]bool{}
	for _, c := range catalogs {
		var described []string
		if !shown[c.session] {
			described, _ = shownDescriptions(prompts[c.session], c.skills)
		}
		shown[c.session] = true
		for i := range c.skills {
			c.skills[i].Description = "unknown"
			if described != nil {
				c.skills[i].Description = described[i]
			}
		}
		value, err := json.Marshal(c.skills)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `update events set data = cast(json_set(cast(data as text), '$.skills', json(?)) as blob) where position = ?`, string(value), c.position); err != nil {
			return err
		}
	}
	return nil
}

var skillListHeaders = []string{
	"Skills (when a skill's description matches the task, load it with `hark skill add NAME`):",
	"Skills (when a skill's description matches the task, load it with `hark skill read NAME`):",
	pastSkillsHeader,
}

// shownDescriptions reads the descriptions of skills back from the one skill list in prompt, which must have exactly
// one line per skill, in their order, each "- NAME: DESCRIPTION", with " (PATH)" after it in the oldest form.
func shownDescriptions(prompt string, skills []describedSkill) ([]string, bool) {
	if len(skills) == 0 {
		return []string{}, true
	}
	lines := strings.Split(prompt, "\n")
	start := -1
	for i, line := range lines {
		for _, header := range skillListHeaders {
			if strings.Contains(line, header) {
				if line != header || start >= 0 {
					return nil, false
				}
				start = i
			}
		}
	}
	if start < 0 || start > 0 && lines[start-1] != "" {
		return nil, false
	}
	listed := lines[start+1:]
	if len(listed) < len(skills) || len(listed) > len(skills) && listed[len(skills)] != "" {
		return nil, false
	}
	var described []string
	for i, skill := range skills {
		description, ok := strings.CutPrefix(listed[i], "- "+skill.Name+": ")
		if !ok {
			return nil, false
		}
		if lines[start] == pastSkillsHeader {
			if description, ok = strings.CutSuffix(description, " ("+skill.Path+")"); !ok {
				return nil, false
			}
		}
		if strings.TrimSpace(description) == "" || description == "unknown" || strings.ContainsFunc(description, unicode.IsControl) {
			return nil, false
		}
		described = append(described, description)
	}
	return described, true
}
