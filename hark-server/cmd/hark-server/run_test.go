package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-server/internal/prompt"
)

var promptCommand = regexp.MustCompile("(?m)^- `hark ([a-z]+)( .*)`\n  (.*)$")

// The server has its own copy of these commands, which are another program's.
func TestTheSystemPromptHasTheCommandsAsTheirHelpDoes(t *testing.T) {
	if !strings.HasSuffix(basePrompt().String(), "\n\n"+prompt.Commands) {
		t.Error("hark-server run's base prompt doesn't end with the commands")
	}
	listed := promptCommand.FindAllStringSubmatch(prompt.Commands, -1)
	if len(listed) != strings.Count(prompt.Commands, "\n- ") || len(listed) == 0 {
		t.Fatalf("read %d commands in prompt/commands.md:\n%s", len(listed), prompt.Commands)
	}
	for _, c := range listed {
		synopsis := "hark " + c[1] + c[2]
		help := clienttest.Output(t, "hark", c[1], "--help")
		// A group that is a command itself, such as events, has only that command's help, which doesn't print the summary.
		if !strings.HasPrefix(help, "Usage: "+synopsis+"\n") && !strings.Contains(help, "\n"+synopsis+"\n    "+c[3]+"\n") {
			t.Errorf("hark %s --help doesn't have what prompt/commands.md says:\n%s\n    %s", c[1], synopsis, c[3])
		}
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
