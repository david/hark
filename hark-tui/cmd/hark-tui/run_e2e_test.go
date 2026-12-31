package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/david/hark/hark-api"
)

func TestTheWindowShowsACommandWaitingRunningAndHowItEnded(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	wait := func(file string) string { return "while [ ! -e " + file + " ]; do sleep 0.01; done" }
	id, err := c.NewSession(t.Context(), api.NewSession{Runtime: "scripted", Script: `bash {"command":"` + wait("turn-go") + `","description":"Wait for the file turn-go"}` + "\nreply PELICAN\n", Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	run := func(command ...string) {
		t.Helper()
		if _, err := c.Call(t.Context(), http.MethodPost, "/sessions/"+id+"/runs", map[string]any{"after": "turn-ended", "command": command, "cwd": s.dir}); err != nil {
			t.Fatal(err)
		}
	}
	touch := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := attach(t, s.env(), id)
	a.waitFor(t, barOf(id, "scripted · context 100%"))
	a.typeLine("go")
	s.await(id, "tool-call-requested", 1)
	run("sh", "-c", wait("run-go"))
	run("sh", "-c", "echo no luck >&2; exit 4")
	a.waitFor(t, "· command waiting: sh -c while", "· command waiting: sh -c echo no luck")

	touch("turn-go")
	a.waitFor(t, "· command running: sh -c while", "· command failed: sh -c echo no luck >&2; exit 4: exit code 4 no luck")
	touch("run-go")
	text := a.wait(t, "the command done", func(text string) bool { return strings.Contains(text, "· command done: sh -c while") })
	if strings.Contains(text, "command waiting") || strings.Contains(text, "command running") || strings.Index(text, "● PELICAN") > strings.Index(text, "command done") {
		t.Errorf("got:\n%s", text)
	}
}
