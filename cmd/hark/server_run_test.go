package main

import (
	"os"
	"path/filepath"
	"testing"

	"hark/prompt"
)

func TestTheSystemPromptHasTheCommandsAsTheirHelpDoes(t *testing.T) {
	if prompt.Commands != systemPromptCommands() {
		t.Errorf("prompt/commands.md isn't the commands' own synopses and summaries:\n%s", systemPromptCommands())
	}
	if basePrompt().String() != prompt.Base+"\n\n"+systemPromptCommands() {
		t.Error("hark server run's base prompt isn't prompt.Base and the commands")
	}
}

func TestListenToken(t *testing.T) {
	for _, c := range []struct {
		name, env  string
		credential []byte
		want       string
	}{
		{"the environment wins", "from-env", []byte("from-credential"), "from-env"},
		{"a credential, without its final newline", "", []byte("from-credential\n"), "from-credential"},
		{"an empty credential", "", []byte{}, ""},
		{"a blank line as the credential", "", []byte("\n"), ""},
		{"a credential of spaces", "", []byte(" \t \n"), ""},
		{"spaces in the environment", "  ", []byte("from-credential"), "from-credential"},
		{"no credential", "", nil, ""},
	} {
		dir := t.TempDir()
		if c.credential != nil {
			if err := os.WriteFile(filepath.Join(dir, "hark-server-token"), c.credential, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("HARK_SERVER_TOKEN", c.env)
		t.Setenv("CREDENTIALS_DIRECTORY", dir)
		if got, err := listenToken("127.0.0.1:0"); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: listenToken() = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
