package main

import (
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"

	"hark/client"
	"hark/events"
)

var contextCommand = command{
	name:    "context",
	args:    "[--cwd DIR] [--runtime R] [--model M] [--effort LEVEL] [--no-parent]",
	summary: `→ {"files","skills","systemPrompt",...}. See what a new session in DIR would load.`,
	about:   `Print what a new session in DIR would load, as {"cwd","files","skills":[{"name","description","path"}],"skipped":[{"path","reason"}],"template","systemPrompt"}: the instruction files ($HOME first, then from the outermost directory in; per directory the first of AGENTS.md, CLAUDE.md), the skill catalog (per directory the first of .agents/skills, .claude/skills; the nearest skill of a name wins), what was skipped and why, and the system prompt they make. That prompt is rendered from the system prompt template, system-prompt.md in the directory of the server's hark.toml, read afresh for every session and every call, or from hark's built-in one when there is no such file; "template" is the file used, or "none". The template's .TopLevel, .Runtime, .Model, .Effort and .Cwd are fixed when a session is created, so context takes the session new flags that set them (without them, the server's defaults) and renders as session new would for the same caller: run by the user, or with --no-parent, the session is top-level; run by a session, it is that session's child. A DIR that doesn't exist or isn't a directory, a model name that is blank or has whitespace, an effort that isn't one of the levels, and a template that doesn't render (error: FILE:LINE: message) fail, exit 1, exactly as session new would. The --system text is not part of it. A fork (hark session fork) loads nothing afresh: it has the original's system prompt and loaded files. The template is Go text/template: the blocks intro, cli, commands (the commands every top-level session is shown, from their help), subagents, child (a spawned session's rules), base (intro, cli, commands and subagents for a top-level session; intro, cli and child for a child), instructions, skills and default (base, instructions and skills, the non-empty ones joined by blank lines) may each be redefined with {{define}}; a file with text of its own renders that, with {{template "default" .}} to include the rest, and one with only definitions renders default. Instruction text and skill descriptions are inserted as text, never parsed. The output's trailing whitespace is trimmed, and an empty one is refused. hark.toml's [context] files and skills replace those lists. Over TCP (an http:// HARK_SERVER), DIR is on the server's machine, and the default is the server's home. With the claude-code runtime, Claude Code adds its own content that this doesn't show (see session new). To load a file into a running session, see hark context add --help.`,
	run:     contextRun,
}

func contextRun(fs *flag.FlagSet, args []string, out io.Writer) error {
	cwd := fs.String("cwd", "", "the directory; locally a relative one is resolved here, over TCP it must be absolute on the server's machine (default: the current directory; over TCP, the server's home)")
	runtime := fs.String("runtime", "", "the runtime (default: the server's default runtime)")
	model := fs.String("model", "", "the model (default: the runtime's default model)")
	effort := fs.String("effort", "", "the thinking effort: "+events.EffortLevels()+" (default: the server's default effort)")
	noParent := fs.Bool("no-parent", false, "render as a top-level session even when a session runs this")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	dir, err := requestCwd(*cwd)
	if err != nil {
		return err
	}
	query := url.Values{}
	for key, value := range map[string]string{"cwd": dir, "runtime": *runtime, "model": *model, "effort": *effort} {
		if value != "" {
			query.Set(key, value)
		}
	}
	if *noParent {
		query.Set("noParent", "true")
	}
	path := "/context"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return call(out, http.MethodGet, path, nil)
}

var contextAddCommand = command{
	name:    "context add",
	args:    "FILE",
	summary: `→ text, not JSON. Load a file whose rules you must keep following, and get its changes.`,
	about:   `Print a file for the agent to keep following, as text, not JSON: a line naming the file by its absolute path, then its text. Run by a session (with its HARK_SESSION_TOKEN), it also registers the file for that session: a context-loaded event, {"sessionId","files":[{"path","sha256"}],"skills":"none"}, records it with the sha256 of the text printed. From then on hark watches the path, as it watches the instruction files and skill catalog the session got when it was created: when the file's text is no longer the one recorded, a short notice from "system", naming the file's path and telling the agent to reload it with hark context add before acting on instructions from it, is added to the messages that start the session's next turn, without the file's text, and the new text's sha256 is recorded in another context-loaded, so the agent is told once per change, and again only if the file changes again. Each such message is followed by a file-change-sent event, {"sessionId","messageId","path","content"}, where content is "text", or "not-text" for a file that is no longer UTF-8 text, whose notice says it can't be shown, since it can't be reloaded; a skill catalog notice is followed by catalog-change-sent, {"sessionId","messageId","added","changed","removed"}, lists of the skill names it told of. They let a client show a notice without reading its text. It never starts a turn or wakes an idle session by itself, and only the latest change is told of. A file replaced by renaming another over it counts as changed; a file that is deleted, unreadable or blank sends nothing until it comes back with new text. A change to the skill catalog gets a short notice instead: a skill added or removed, or one whose description changed (a body edit alone is no news, and a description recorded as "unknown" for a past session is never reported as changed); a skill loaded with hark skill add is left out, since its file's own notice is sent. Use it only for files whose rules must keep being followed (instructions, plans, doc/overview.md), not for code. Locally a relative FILE is resolved against the current directory, wherever the session's bash has cd'd, not the session's starting cwd; over TCP (an http:// HARK_SERVER) FILE must be absolute, on the server's machine. A FILE that doesn't exist, isn't a regular file once symlinks are followed (a directory, a device, a FIFO), can't be read, is blank or isn't UTF-8 text fails, and nothing is recorded. From outside a session the file is printed and nothing is recorded.`,
	run:     contextAdd,
}

func contextAdd(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	path, err := requestCwd(positional[0])
	if err != nil {
		return err
	}
	return addContext(out, "/context/files", map[string]string{"path": path})
}

func requestCwd(cwd string) (string, error) {
	server, err := client.ServerAddress(os.Getenv)
	if err != nil {
		return "", err
	}
	return client.RequestCwd(server, cwd)
}
