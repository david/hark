package main

import (
	"encoding/json/jsontext"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"unicode/utf8"

	client "github.com/david/hark/hark-client"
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
	effort := fs.String("effort", "", "the thinking effort, a level as in hark session new --help (default: the server's default effort)")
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

var contextReplaceCommand = command{
	name:    "context replace",
	args:    "--session ID --up-to N [--runtime-session RID] [--cost USD] [--usage JSON]",
	summary: `→ {"position"}. Replace what the model sees of a session up to log position N with the text on standard input, such as your own summary, from its next turn on; the log keeps everything.`,
	about: `Read a text from standard input and have it stand for all that happened in session ID up to log position N. Print {"sessionId":"...","position":M}, the position of the context-replaced event it recorded, which holds the text. With a summary from any program:

  hark session history ID > h.json
  jq -r .text h.json | my-model "Summarise this" |
    hark context replace --session ID --up-to $(jq .upTo h.json)

The next turn to start gets a new runtime session that begins with a note that the conversation was replaced and how to search the full history, then the text, then the turns after N as text, then its new messages. A turn that is running goes on unchanged and is one of the turns after N. The text also counts when the runtime later loses its session: hark then starts again from it, not from the whole history. If the first turn on the text fails before the model has surely received it, the next turn gets it again. A fork made afterwards has the replacement too; one made before doesn't. The new session starts with a cold prompt cache.

The session keeps its ID, title and log: message read, events and tui still show every message, and tui adds the line "context replaced".

To try another text, give the same N again: the latest replacement wins. To undo a replacement, replace it with the conversation itself:

  hark session history --all --fit ID > all.json
  jq -r .text all.json |
    hark context replace --session ID --up-to $(jq .upTo all.json)

The model then gets the conversation back as text, with long command output cut off, and a very long conversation shortened, which the text marks and "shortened":true in all.json tells.

The text may be at most 300 KB (307200 bytes). A longer one is refused, never cut, and nothing changes; the --fit of hark session history shortens what that prints. The text and the turns after it are kept to about 400 KB together. When those turns don't fit, the oldest commands and their output are left out first, then replies before a turn's last one, then all but the start of long messages, and at last whole turns; the text is never cut, and the model is told that something is missing and how to find it in the log.

--runtime-session RID replaces the context with a runtime's own session instead of a text; nothing is read from standard input. With the claude-code runtime, RID is the ID of a Claude Code session, in the session's own directory. Hand over a copy that nothing else uses: the next turn goes on in it and writes to it. Never give the session's own, which hark session show prints as "runtimeSession". hark refuses an RID that a session of its own already uses, and can't know of any other use. The turn first gets a note that the conversation was replaced and how to search the full history, then the turns after N as text. hark doesn't look whether RID exists: when the runtime doesn't have it as the turn starts, or refuses it, the turn starts a new runtime session from the latest text that replaced the context, or else from the whole history, as text, kept to about 400 KB.

--cost and --usage say what making the replacement cost, for the totals of hark session show; without them, context-replaced has "unknown".

It is refused for a blank text; a killed session; a position past the end of the log; one in the middle of a turn, or past a turn that the model may not have received (it failed or was stopped before the model answered) and not past a later one that it did, where the error names the nearest usable one; and one before the end of an earlier replacement. An archived session is accepted, and uses the replacement once it is unarchived. hark session compact hands over a compacted copy in this way. Of a replacement and a compaction, the later one counts: replacing the context makes a compaction fail that is running or waiting, and the session can't be compacted until the model has answered a turn on the new context.`,
	run: contextReplace,
}

func contextReplace(fs *flag.FlagSet, args []string, out io.Writer) error {
	session := fs.String("session", "", "the `ID` of the session whose context to replace")
	upTo := fs.Int64("up-to", 0, "the log position up to which the replacement stands for the conversation: upTo of hark session history, or of runtimeSession in hark session show")
	runtimeSession := fs.String("runtime-session", "", "the ID, `RID`, of a runtime session to go on in, which nothing else uses (default: replace with the text on standard input)")
	body := map[string]any{}
	fs.Func("cost", "what making the replacement cost, in `USD` (default: unknown)", func(raw string) error {
		cost, err := strconv.ParseFloat(raw, 64)
		body["costUsd"] = cost
		return err
	})
	fs.Func("usage", "the tokens that making the replacement used, as `JSON`: {\"inputTokens\",\"outputTokens\",\"cacheReadTokens\",\"cacheCreationTokens\"} (default: unknown)", func(raw string) error {
		body["usage"] = jsontext.Value(raw)
		if !jsontext.Value(raw).IsValid() {
			return errors.New("not JSON")
		}
		return nil
	})
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *session == "" {
		return usageError{errors.New("--session is required")}
	}
	if *upTo == 0 {
		return usageError{errors.New("--up-to is required")}
	}
	body["upTo"] = *upTo
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "runtime-session" })
	if given {
		if *runtimeSession == "" {
			return usageError{errors.New("--runtime-session is blank")}
		}
		body["runtimeSessionId"] = *runtimeSession
	} else {
		text, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		if !utf8.Valid(text) {
			return errors.New("the text on standard input is not valid UTF-8")
		}
		body["text"] = string(text)
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(*session)+"/context", body)
}
