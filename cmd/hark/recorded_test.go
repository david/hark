package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"hark/api/recorded"
	"hark/client/clienttest"
)

func TestTheCommandsRequestsAreAsRecorded(t *testing.T) {
	srv := recorded.NewRecorder(t, map[string]string{
		"/sessions/a/next-image": `{"nextImage":4}`,
		"/context/files":         `{"path":"/home/you/AGENTS.md","text":"Be brief."}`,
		"/skills/deploy/add":     `{"path":"/home/you/SKILL.md","text":"Push."}`,
		"/events":                ``,
		"/sessions/a/events":     ``,
	})
	t.Setenv("HARK_SERVER", srv.URL)
	t.Setenv("HARK_SERVER_TOKEN", "the-server-token")
	t.Setenv("HARK_CLIENT", "my-client")
	t.Setenv("HARK_SESSION_TOKEN", "")
	t.Setenv("HARK_TOOL_CALL_ID", "the-call")
	t.Chdir(t.TempDir())
	for name, data := range map[string][]byte{
		"system.md": []byte("Be brief."),
		"script":    []byte("reply ok\n"),
		"in.txt":    []byte("text on stdin\n"),
		"a.png":     clienttest.PNG(1, 1, false),
	} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	const inSession = "in a session: "
	var got []recorded.Sent
	for _, words := range [][]string{
		{"server", "version"},
		{"session", "new"},
		{"session", "new", "--title", "Fix it", "--runtime", "scripted", "--model", "opus", "--effort", "high", "--cwd", "/home/you", "--system", "system.md", "--script", "script", "--no-parent"},
		{inSession, "session", "new"},
		{"session", "fork", "--title", "Plan B", "a"},
		{"session", "fork", "a"},
		{"session", "list"},
		{"session", "list", "--cwd", "/home/you", "--children", "--archived", "--spawned-by", "a"},
		{"session", "list", "--all"},
		{"session", "show", "a/b"},
		{"session", "title", "a", "Fix it"},
		{"session", "compact", "a"},
		{"session", "history", "a"},
		{"session", "history", "--all", "--fit", "a"},
		{"session", "interrupt", "a"},
		{"session", "kill", "a"},
		{"session", "archive", "a"},
		{"session", "unarchive", "a"},
		{inSession, "session", "subscribe", "a"},
		{inSession, "session", "subscribe", "a", "turn-ended,session-killed"},
		{inSession, "session", "unsubscribe", "a"},
		{"message", "send", "--session", "a", "hello"},
		{"message", "send", "--session", "a", "--stdin"},
		{"message", "send", "--session", "a", "--schedule", "nightly:gave-up", "hello"},
		{"message", "send", "--session", "a", "--image", "a.png", "--image", "a.png", "[image] and [image]"},
		{"message", "read", "--session", "a"},
		{"message", "read", "--session", "a", "--last"},
		{"context"},
		{"context", "--cwd", "/home/you", "--runtime", "scripted", "--model", "opus", "--effort", "high", "--no-parent"},
		{"context", "add", "/home/you/AGENTS.md"},
		{"context", "replace", "--session", "a", "--up-to", "9"},
		{"context", "replace", "--session", "a", "--up-to", "9", "--runtime-session", "r", "--cost", "0.5", "--usage", `{"inputTokens":1,"outputTokens":2,"cacheReadTokens":3,"cacheCreationTokens":4}`},
		{"skill", "add", "deploy"},
		{"skill", "add", "deploy", "--cwd", "/home/you"},
		{inSession, "skill", "add", "deploy"},
		{"skill", "read", "deploy"},
		{"events", "append", "--session", "a", "--type", "client:note", "--payload", `{"n": 1}`},
		{"events", "append", "--session", "a", "--type", "client:note", "--payload", `{}`, "--window", "w"},
		{"events", "--all"},
		{"events", "a", "--history", "--since", "3", "--type", "turn-ended,client:note"},
		{"run", "--session", "a", "--after", "turn-ended", "--", "make", "test"},
		{"run", "--session", "a", "--after", "turn-ended", "--hold-next-turn", "--", "true"},
	} {
		by := "hark " + strings.Join(words, " ")
		t.Setenv("HARK_SESSION_TOKEN", "")
		if words[0] == inSession {
			words = words[1:]
			by = inSession + "hark " + strings.Join(words, " ")
			t.Setenv("HARK_SESSION_TOKEN", "the-session-token")
		}
		in, err := os.Open("in.txt")
		if err != nil {
			t.Fatal(err)
		}
		stdin := os.Stdin
		os.Stdin = in
		var stdout, stderr bytes.Buffer
		status := run(words, &stdout, &stderr)
		os.Stdin = stdin
		in.Close()
		if status != 0 {
			t.Fatalf("%s: exit %d: %s", by, status, stderr.String())
		}
		got = append(got, recorded.Sent{By: by, Requests: srv.Take()})
	}

	recorded.Check(t, recordings, recorded.CLIRequestsFile, *update, got)
	for _, cmd := range commands {
		if slices.Contains([]string{"server run", "mw run", "mw exec", "runner"}, cmd.name) {
			continue
		}
		if !slices.ContainsFunc(got, func(s recorded.Sent) bool {
			return strings.HasPrefix(strings.TrimPrefix(s.By, inSession)+" ", "hark "+cmd.name+" ")
		}) {
			t.Errorf("the command hark %s has no recording", cmd.name)
		}
	}
}

// recordings is absolute, as the test changes its directory.
var recordings, _ = filepath.Abs("../../api/recorded")
