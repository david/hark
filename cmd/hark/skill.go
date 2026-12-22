package main

import (
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

var skillAddCommand = command{
	name:           "skill add",
	inSystemPrompt: true,
	args:           "NAME [--cwd DIR]",
	summary:        `→ text, not JSON. Load a skill by name, then follow it.`,
	about:          `Find a skill's SKILL.md by name and add it exactly as hark context add adds a file (see hark context add --help): print a line naming the file, whose folder is where the paths it mentions start, then its text, as text, not JSON. Run by a session (with its HARK_SESSION_TOKEN), NAME is searched for on the session's skills path when the command runs, like a command on PATH: the skills a new session in the session's own cwd would be shown (see hark context), so a skill added or renamed since the session started loads by its new name, even mid-turn, and the session's catalog, which its system prompt shows and which is recorded with session-created in a context-loaded event, {"sessionId","files":[{"path","sha256"}],"skills":[{"name","path","sha256"}]}, is not consulted. The path comes from the cwd the session was created in, not where its bash has cd'd since, and --cwd is ignored. Adding is recorded as a skill-added event, {"sessionId","turnId","toolCallId","skill","path"}, naming the bash call that ran it, from HARK_TOOL_CALL_ID, which hark sets in each bash call, and with the file's context-loaded. A later change to the file is sent as hark context add's are, with a file-change-sent event naming its path. From anywhere else, NAME is looked up in the skills a new session in DIR would get (see hark context), and nothing is recorded. A NAME that isn't there fails and lists the names that are there now; one that the session's catalog listed also says it was removed or renamed since the session started. Over TCP (an http:// HARK_SERVER), DIR is on the server's machine, and the default is the server's home.`,
	run:            skillAdd,
}

// skill read is what the frozen system prompts of sessions made before skill add say.
var skillReadCommand = command{
	name:    "skill read",
	args:    skillAddCommand.args,
	summary: skillAddCommand.summary,
	about:   "The old name of hark skill add, kept for sessions whose system prompt names it. " + skillAddCommand.about,
	run:     skillAdd,
	hidden:  true,
}

func skillAdd(fs *flag.FlagSet, args []string, out io.Writer) error {
	cwd := fs.String("cwd", "", "outside a session, the directory whose skills to look in; locally a relative one is resolved here, over TCP it must be absolute on the server's machine (default: the current directory; over TCP, the server's home)")
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	body := map[string]string{}
	if os.Getenv("HARK_SESSION_TOKEN") != "" {
		body["toolCallId"] = os.Getenv("HARK_TOOL_CALL_ID")
	} else {
		dir, err := requestCwd(*cwd)
		if err != nil {
			return err
		}
		if dir != "" {
			body["cwd"] = dir
		}
	}
	return addContext(out, "/skills/"+url.PathEscape(positional[0])+"/add", body)
}

func addContext(out io.Writer, path string, body any) error {
	c, err := connect()
	if err != nil {
		return err
	}
	response, err := c.Call(context.Background(), http.MethodPost, path, body)
	if err != nil {
		return err
	}
	var file struct {
		Path string `json:"path"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(response, &file); err != nil {
		return err
	}
	text := file.Text
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, err = fmt.Fprintf(out, "File %s:\n\n%s", file.Path, text)
	return err
}
