package server_test

import (
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"hark/events"
	"hark/prompt"
	"hark/server"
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
