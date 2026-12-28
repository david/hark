package main

import (
	"encoding/json/jsontext"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func changedFileLine(t *testing.T, serverHome, path string) string {
	t.Helper()
	t.Setenv("HOME", "/home/you")
	m := newModel(t.Context(), &fakeAPI{}, "hark-tui", api.Session{SessionID: "s1", Model: "opus", Home: serverHome})
	m.observe = func(string) {}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	var events []client.Event
	for _, e := range [][2]string{
		{"session-created.v1", `{"cwd":"/w/main"}`},
		{"message-received.v1", `{"messageId":"s1","from":"system","text":"File changed."}`},
		{"file-change-sent.v1", `{"messageId":"s1","path":` + strconv.Quote(path) + `,"content":"text"}`},
	} {
		events = append(events, client.Event{Event: api.Event{Position: int64(len(events) + 1), Type: e[0], Data: jsontext.Value(e[1]), Metadata: jsontext.Value(`{"actor":"system"}`)}})
	}
	m.events(events...)
	first, _, _ := strings.Cut(ansi.Strip(strings.Join(m.lines, "\n")), "\n")
	return strings.TrimSpace(first)
}

func TestAChangedFileIsNamedFromTheServersHome(t *testing.T) {
	for _, test := range []struct {
		name, serverHome, path, want string
	}{
		{"under the server's home", "/var/home/you", "/var/home/you/Projects/x/AGENTS.md", "~/Projects/x/AGENTS.md changed"},
		{"in the session's folder", "/var/home/you", "/w/main/AGENTS.md", "AGENTS.md changed"},
		{"outside the server's home", "/var/home/you", "/home/you/AGENTS.md", "/home/you/AGENTS.md changed"},
		{"an older server, under the local home", "", "/home/you/Projects/x/AGENTS.md", "~/Projects/x/AGENTS.md changed"},
		{"an older server, outside the local home", "", "/var/home/you/AGENTS.md", "/var/home/you/AGENTS.md changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			want := contextGlyph + "  " + test.want
			if got := changedFileLine(t, test.serverHome, test.path); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
