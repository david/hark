package server_test

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/prompt"
	"github.com/david/hark/hark-server/internal/server"
)

func TestATopLevelSessionsSystemPromptStartsWithTheBasePrompt(t *testing.T) {
	base, err := events.ParseSystemPrompt(prompt.Base)
	if err != nil {
		t.Fatal(err)
	}
	srv := startServer(t, func(cfg *server.Config) { cfg.BasePrompt = base })
	srv.createSession(t)
	srv.createSession(t)

	for _, id := range []string{"00000000-0000-7000-8000-000000000001", "00000000-0000-7000-8000-000000000002"} {
		resp, err := srv.http.Get("http://hark/sessions/" + id)
		if err != nil {
			t.Fatal(err)
		}
		var session struct {
			SystemPrompt string `json:"systemPrompt"`
		}
		err = json.UnmarshalRead(resp.Body, &session)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("got %s, %v", resp.Status, err)
		}
		if topLevel, _, _ := strings.Cut(prompt.Base, "\n\n## Your spawner"); !strings.HasPrefix(session.SystemPrompt, topLevel) {
			t.Errorf("session %s's system prompt doesn't start with the top-level base prompt: %q", id, session.SystemPrompt)
		}
	}
}

func TestTheContextOfASessionIsRefusedForATitleItCouldntHave(t *testing.T) {
	srv := startServer(t)
	cwd := t.TempDir()
	for title, want := range map[string]struct {
		code int
		body string
	}{
		"Fix login":              {http.StatusOK, `"systemPrompt"`},
		" ":                      {http.StatusBadRequest, "a title is blank"},
		"one\ntwo":               {http.StatusBadRequest, "a title is one line"},
		strings.Repeat("x", 201): {http.StatusBadRequest, "a title is at most 200 characters"},
	} {
		resp, err := srv.http.Get("http://hark/context?" + url.Values{"cwd": {cwd}, "title": {title}}.Encode())
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != want.code || !strings.Contains(string(body), want.body) {
			t.Errorf("%q: got %s, %s, %v; want %d with %q", title, resp.Status, body, err, want.code, want.body)
		}
	}
}
