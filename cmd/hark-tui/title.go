package main

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"hark/client"
)

const untitled = "New session"

var checkoutFolders = []string{"main", "master", "repo", "worktrees"}

func windowTitle(session client.Session) string {
	title := session.Title
	if title == "" {
		title = untitled
	}
	// The renderer puts the title in an escape sequence as it is, which a control character would end.
	return printable("[" + projectOf(session.Cwd) + "] " + title)
}

func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// projectOf reads the cwd as text only: the server may be on another machine.
func projectOf(cwd string) string {
	folders := strings.FieldsFunc(cwd, func(r rune) bool { return r == '/' })
	for i := 1; i < len(folders); i++ {
		if slices.Contains(checkoutFolders, folders[i]) {
			return folders[i-1]
		}
	}
	if len(folders) == 0 {
		return "/"
	}
	return folders[len(folders)-1]
}

func (m *model) retitle(e client.Event) {
	if e.Name() != "session-titled" {
		return
	}
	var data struct {
		SessionID string `json:"sessionId"`
		Title     string `json:"title"`
	}
	// A fork's history has its original's titles too.
	if json.Unmarshal(e.Data, &data) == nil && data.SessionID == m.session.SessionID && data.Title != "" {
		m.session.Title = data.Title
	}
}
