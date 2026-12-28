package main

import (
	"encoding/json/jsontext"
	"testing"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func TestTheWindowTitleNamesTheProjectFromTheCwd(t *testing.T) {
	for cwd, want := range map[string]string{
		"/home/you/Projects/acme/main":               "acme",
		"/home/you/Projects/acme/master":             "acme",
		"/home/you/Projects/acme/repo":               "acme",
		"/home/you/Projects/acme/worktrees/fix-logs": "acme",
		"/home/you/Projects/acme/worktrees/main":     "acme",
		"/home/you/Projects/acme/main/cmd/x":         "acme",
		"/home/you/Projects/acme/main/":              "acme",
		"/home/you/notes":                            "notes",
		"/home/you/domain":                           "domain",
		"/main":                                      "main",
		"/worktrees/x":                               "x",
		"/":                                          "/",
	} {
		if got := windowTitle(api.Session{Cwd: cwd, Title: "Fix login"}); got != "["+want+"] Fix login" {
			t.Errorf("%s: got %q, want project %q", cwd, got, want)
		}
	}
}

func TestTheWindowTitleHoldsNoControlCharacters(t *testing.T) {
	got := windowTitle(api.Session{Cwd: "/w/a\x07b/main", Title: "one\ntwo\x1b]0;x\x07\u009c"})
	if want := "[a b] one two ]0;x  "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheWindowTitleFollowsTheSessionsTitle(t *testing.T) {
	m := newModel(t.Context(), &fakeAPI{}, "hark-tui", api.Session{SessionID: "s1", Cwd: "/home/you/Projects/acme/main"})
	m.observe = func(string) {}
	for i, step := range []struct{ title, want string }{
		{"", "[acme] New session"},
		{"Fix login", "[acme] Fix login"},
		{"Fix logout", "[acme] Fix logout"},
	} {
		if step.title != "" {
			m.events(client.Event{Event: api.Event{Position: int64(i), Type: "session-titled.v1", Data: jsontext.Value(`{"sessionId":"s1","title":"` + step.title + `"}`)}})
		}
		if got := m.View().WindowTitle; got != step.want {
			t.Errorf("got %q, want %q", got, step.want)
		}
	}
}

func TestAForksWindowTitleIsNeverItsOriginals(t *testing.T) {
	m := newModel(t.Context(), &fakeAPI{}, "hark-tui", api.Session{SessionID: "s2", Cwd: "/home/you/Projects/acme/main"})
	m.observe = func(string) {}
	for i, step := range []struct{ session, title, want string }{
		{"s1", "Fix login", "[acme] New session"},
		{"s2", "Try another way", "[acme] Try another way"},
	} {
		m.events(client.Event{Event: api.Event{Position: int64(i + 1), Type: "session-titled.v1", Data: jsontext.Value(`{"sessionId":"` + step.session + `","title":"` + step.title + `"}`)}})
		if got := m.View().WindowTitle; got != step.want {
			t.Errorf("got %q, want %q", got, step.want)
		}
	}
}
