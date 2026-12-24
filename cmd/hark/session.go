package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"flag"
	"fmt"
	"hark/events"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"hark/client"
)

var sessionNewCommand = command{
	name:           "session new",
	inSystemPrompt: true,
	args:           "[--title TEXT] [--model M] [--effort LEVEL] [--cwd DIR] [--system FILE] [--no-parent]",
	summary:        `→ {"sessionId"}. Create a session, optionally titled TEXT, a few words on its task. Run from a session, it is your child and you're told when its turns end; --no-parent makes it top-level.`,
	about:          `Create a session and print {"sessionId":"..."}. --title TEXT is its title, which session list and show print: a few words on its task, one line, not blank, at most 200 characters. It may be left out: hark never makes one up, and a session without one has "title": null. The title is recorded as a session-titled event, {"sessionId","title"}, right after session-created; hark session title changes it. Run by a session (with its HARK_SESSION_TOKEN), it makes the new session that session's child: its "spawnedBy" names the caller, and its bash gets HARK_PARENT_ID; from anywhere else, "spawnedBy" is "none". --no-parent makes "spawnedBy" "none" even when a session runs it: the new session is listed at the top level, its bash gets no HARK_PARENT_ID, and killing the caller doesn't kill it, but session-created still names the caller as its actor. A killed or archived session can't create a session, with or without --no-parent. A child's spawner is subscribed to it: each time the child's turn ends, the spawner gets a message from "session:<id>" whose text is a short JSON notice, {"type","reason","errors","durationMs","tokens"}, where durationMs is the turn's time, commands included, and tokens its {"in","out"}, without the input read from the cache, or "none" when the runtime reported none; hark events has the whole event. It is recorded as a subscribed event, {"sessionId","subscriber","events"}, after session-created. A session with no spawner has no subscriber. A spawner that wants other events, or none, runs hark session subscribe or hark session unsubscribe after session new and before its first message send: a new session does nothing until its first message, so nothing is missed. --effort sets how much thinking Claude Code does: default (the model's own, and claude gets no --effort), low, medium, high, xhigh or max; lower is cheaper and faster. Without it the session gets the server's default (server run --effort); the session keeps its effort for good, and a model that doesn't offer a level is given the nearest one it does by Claude Code. The scripted runtime records it and ignores it. Over TCP (an http:// HARK_SERVER), --cwd is a directory on the server's machine, and the default is the server's home. Its system prompt is hark's base prompt, the instruction files and skill catalog for its directory (see hark context), rendered from the system prompt template when the server has one (see hark context), then the --system file's text when given, always last and outside the template. A template that doesn't render refuses the session with error: FILE:LINE: message, and nothing is created. With the claude-code runtime, Claude Code also adds content that hark doesn't control or see: a billing header and an identity line before that prompt, an # Environment block, and a <system-reminder> with the account's email in the first user message. The scripted runtime, for tests, needs --script: a file of turns separated by "---" lines, one step per line: bash {"command":...,"description":...,"env":{...},"stdin":...}, reply TEXT, reply-stdout (the last bash stdout), reply-input (the turn's messages, one "from: text" per line) or fail TEXT.`,
	run:            sessionNew,
}

func sessionNew(fs *flag.FlagSet, args []string, out io.Writer) error {
	runtime := fs.String("runtime", "", "the runtime (default: the server's default runtime)")
	model := fs.String("model", "", "the model (default: the runtime's default model)")
	effort := fs.String("effort", "", "the thinking effort: "+events.EffortLevels()+" (default: the server's default effort)")
	cwd := fs.String("cwd", "", "the session's working directory; locally a relative one is resolved here, over TCP it must be absolute on the server's machine (default: the current directory; over TCP, the server's home)")
	system := fs.String("system", "", "a file whose text is added to hark's base system prompt")
	script := fs.String("script", "", "the scripted runtime's script file")
	noParent := fs.Bool("no-parent", false, `make "spawnedBy" "none" even when a session runs this`)
	title := fs.String("title", "", `the session's title, one line (default: none)`)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	dir, err := requestCwd(*cwd)
	if err != nil {
		return err
	}
	var prompt []byte
	if *system != "" {
		if prompt, err = os.ReadFile(*system); err != nil {
			return err
		}
	}
	var scriptText []byte
	if *script != "" {
		if scriptText, err = os.ReadFile(*script); err != nil {
			return err
		}
	}
	body := map[string]any{
		"script":       string(scriptText),
		"cwd":          dir,
		"runtime":      *runtime,
		"model":        *model,
		"effort":       *effort,
		"systemPrompt": string(prompt),
		"noParent":     *noParent,
		"title":        *title,
	}
	return call(out, http.MethodPost, "/sessions", body)
}

var sessionForkCommand = command{
	name:    "session fork",
	args:    "[--title TEXT] ID",
	summary: `→ {"sessionId","forkedFrom"}. Start a new session that remembers everything session ID knows so far, and goes on separately. Use it to ask several things of one session that has loaded a lot.`,
	about: `Create a session that knows everything session ID knows up to its latest finished turn, and print {"sessionId":"...","forkedFrom":{"sessionId":"...","position":N}}: the new session, the one it was forked from, and the log position up to which they share their history. The fork does nothing, and costs nothing, until its first message. From then on neither session sees what the other does, whichever gets a message first, and a session can be forked any number of times, and so can a fork.

The fork has the original's system prompt, runtime, model, effort and directory, and none of its title, subagents, subscribers, branches or worktrees. --title TEXT is its title, as in hark session new. Run by a session (with its HARK_SESSION_TOKEN), it makes the fork that session's child, which it is told about as in hark session new; from anywhere else the fork is top-level. The fork's first message goes with a note that tells it its own ID, which session it was forked from, and who created it. Files aren't copied: both sessions work in the same directory. A file that the original loaded and that has changed since is told to the fork with its first message.

Messages waiting for the original's next turn stay with the original alone. The fork's totals start at zero: what the original cost isn't counted again. With the claude-code runtime, both read the shared conversation from the prompt cache while it is warm (about an hour). The original's next turn after a fork restarts its Claude Code process, once.

hark message read prints a fork's whole conversation, with "inheritedFrom" on the messages from before the fork; --last gives only a reply of its own. hark events prints only the fork's own events, or with --history the inherited ones too.

It is refused for a session whose turn is running (wait for its turn-ended, or interrupt it), so also for a session that forks itself, as the turn that runs the command isn't finished (hark run can have the server fork it once it is); and for a killed or archived one (hark session unarchive brings that back). A killed or archived session can't fork another.

Any other session can be forked, whatever state its Claude Code session is in. One that never had a turn gives a fork that starts afresh. One that was compacted gives a fork that has the summary, as the original's next turn would, and what happened since as text; during a compaction, the fork has the whole conversation. One whose context was replaced gives a fork that has the replacement. When Claude Code has lost its transcript, the fork's first message goes with the conversation as text, shortened if it is very long. What happens to the original afterwards, also when it is compacted, archived or killed, changes nothing for the fork.`,
	run: sessionFork,
}

func sessionFork(fs *flag.FlagSet, args []string, out io.Writer) error {
	title := fs.String("title", "", "the fork's title, one line (default: none)")
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/fork", map[string]string{"title": *title})
}

const contextAbout = ` "context" is how full the session's context is, {"used","window","left","added"}. "used" is the tokens the session held at the last request to the model of its latest turn (turn-ended's contextTokens: input and cached tokens, without that request's reply); a turn in which the model answered nothing doesn't change it, and a running turn counts only once it ends. "window" is the model's context window in tokens, as the runtime last reported it. "left" is the percentage of the window still free, 0 to 100. "added" is how much the latest turn added: its "used" less the one of the turn before, so that turn's messages, commands and output and the earlier turn's last reply; it can be negative. What isn't known is "none": "used" before the model has answered a turn, "window" when the runtime never reported one (the scripted one doesn't), "left" without both, and "added" for a first turn, which has no earlier size to compare with (its "used" is all it holds, system prompt included), or one that had to start a new runtime session from hark's history. After a compaction "used" is "compacted", and after hark session replace-context "replaced", and "left" and "added" are "none", until a turn on the new context ends: the old size no longer holds, and a turn that ran beside the change doesn't count. That first turn gives "used" again, with "added" "none". In jq a string compares as greater than any number, so test .context.used | numbers.`

var sessionListCommand = command{
	name:           "session list",
	inSystemPrompt: true,
	args:           "[--cwd DIR] [--children] [--archived | --all] [--spawned-by ID]",
	summary:        `→ [{"sessionId","title","status","cwd","spawnedBy","context",...}], oldest first. Find sessions: top-level ones from every directory by default; --cwd DIR only those in DIR or below; --children adds child sessions; --spawned-by lists one session's children; archived ones are hidden unless --archived (only them) or --all (both).`,
	about:          `Print the sessions as a JSON array, oldest first, each {"sessionId","title" (null when untitled),"runtime","model","effort","cwd","spawnedBy","forkedFrom","status","archived","createdAt","waiting","context","position"}. "waiting" is how many messages it has received that no turn has taken yet; hark session show lists them. "position" is the same on every row: the event log position the list was read at, so every later event that changes it comes after it, and hark events --all --follow --since POSITION picks up exactly where the list leaves off. By default: the top-level sessions ("spawnedBy" is "none") that aren't archived, from every directory. --cwd DIR keeps only the sessions whose "cwd" is DIR or a directory below it, whole names only: /x/hark matches /x/hark/sub, not /x/hark-old. Locally a relative DIR is resolved against the current directory; over TCP (an http:// HARK_SERVER) DIR is a directory on the server's machine and must be absolute. --children adds child sessions to the list. --spawned-by ID prints only the sessions that session created, children whatever the defaults, so it implies --children. Archived sessions are left out; --archived prints only them, --all both, each together with the other flags (--archived alone leaves out archived children, --archived --children has them), and the two can't be combined.` + contextAbout,
	run:            sessionList,
}

func sessionList(fs *flag.FlagSet, args []string, out io.Writer) error {
	spawnedBy := fs.String("spawned-by", "", "only the sessions this session spawned (its direct children)")
	children := fs.Bool("children", false, "include child sessions, which are left out by default")
	cwd := fs.String("cwd", "", "only sessions whose directory is DIR or below it; locally a relative one is resolved here, over TCP it must be absolute on the server's machine (default: every directory)")
	archived := fs.Bool("archived", false, "only archived sessions")
	all := fs.Bool("all", false, "every session, archived or not")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *archived && *all {
		return errors.New("--archived and --all can't be used together")
	}
	query := url.Values{}
	if *spawnedBy != "" {
		query.Set("spawnedBy", *spawnedBy)
	}
	if *children {
		query.Set("children", "true")
	}
	if *cwd != "" {
		dir, err := requestCwd(*cwd)
		if err != nil {
			return err
		}
		query.Set("cwd", dir)
	}
	if *archived {
		query.Set("archived", "only")
	}
	if *all {
		query.Set("archived", "all")
	}
	path := "/sessions"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return call(out, http.MethodGet, path, nil)
}

var sessionShowCommand = command{
	name:           "session show",
	inSystemPrompt: true,
	args:           "ID",
	summary:        `→ one session: title, status, model, effort, context size, pending messages, totals, system prompt. Check on a session.`,
	about:          "Print one session as JSON: its title, its model and effort, its system prompt and the rest of what session list shows, its pending messages, its context and its totals, and \"home\", the server's home folder." + contextAbout,
	run:            sessionShow,
}

func sessionShow(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodGet, "/sessions/"+url.PathEscape(positional[0]), nil)
}

var sessionCompactCommand = command{
	name:    "session compact",
	args:    "ID",
	summary: `→ {"position"}. Shrink what the model receives of a session's history to a summary, from its next turn on; the log keeps everything.`,
	about: `Ask for session ID to be compacted in the background and print {"sessionId":"...","position":N}, the log position of the compaction-requested event it recorded. It returns at once. The compaction starts once no turn is running, which compaction-started records with coversTo, the log position it covers up to. hark events ID --since POSITION --follow --type session-compacted,compaction-failed tells how it ended.

The server copies the session's Claude Code session and runs /compact on the copy. The session is never blocked: its turns carry on with the whole history, and the first turn to start once the copy is done runs on the copy, with a note that says so and how to search the full history, and the turns that happened meanwhile, added as text. The session keeps its ID, title and log: message read, events and tui still show every message. If it fails, compaction-failed says why, {"sessionId","error"}, and the session goes on as before; a server that stops midway makes it fail too, but a compaction still waiting for a turn to end outlives a restart. A compaction costs a request, however small the session is; session show counts what it used and cost in the totals.

A session with a turn running can be compacted, its own from its own bash too: that turn runs on to its end with its context, and the compaction then starts and covers it, also when it was interrupted. Messages already waiting start the next turn at once, on the whole history. A turn stopped before the model answered anything isn't covered, so its messages are part of what the next turn gets as text. That text is kept to about 400 KB: the oldest commands and their output are left out first, never a whole message, though a very long one may be cut off. It is refused for a killed or archived session, one already being compacted or waiting to be, one the model has answered no turn of since it was created, last compacted or had its context replaced (hark session replace-context), unless a turn is running, and a session on the scripted runtime. Killing the session stops its compaction, and one still waiting fails when the session is killed or archived. Replacing the session's context makes a compaction fail that is running or waiting, as the replacement counts.`,
	run: sessionCompact,
}

func sessionCompact(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/compact", nil)
}

var sessionHistoryCommand = command{
	name:    "session history",
	args:    "[--all] [--fit] ID",
	summary: `→ {"upTo","shortened","text"}. A session's conversation as one text, and the log position it reaches: what to summarise for session replace-context.`,
	about: `Print session ID's conversation as text, {"upTo":N,"shortened":false,"text":"..."}: its finished turns, oldest first, with who sent each message, the replies, and each command with its exit status and output. upTo is the log position the text reaches, to give to hark session replace-context. It ends with the last turn that the model is known to have received. A turn that is running isn't in it, so it works while the session is busy; so it does for a killed or archived session. Nor are later turns that failed or were stopped before the model answered: the session's next turn tells the model their messages again, also after a replacement. A fork's text starts with what it inherited.

When the session's context was replaced, the text starts with the latest replacement, followed by the turns it doesn't cover: what the model has, or gets with the next turn. --all gives every turn up to there instead, as they happened, with no replacement.

--fit shortens the text to what hark session replace-context accepts, 300 KB, when it is longer; "shortened" is then true, and otherwise always false. The newest turns are kept before the oldest: left out first are the oldest commands with their output, then replies before a turn's last one, then all but the first 4 KB of long messages and last replies, and at last whole turns. The text marks each place, as in [left out from here on: 12 commands with their output] and [left out: the 3 oldest turns]. A replacement that the text starts with stays whole; when it leaves no room for the turns after it, --fit is refused, and --all --fit helps.

Without --fit, messages and replies are whole, however long the text gets. Always, a command's stdout and stderr are cut off after 4 KB each, marked with [truncated, see event N]; hark events ID --history --since N-1 has all of it. Images are only named. A turn that failed or was stopped before the model answered is marked as such when a later one gave the model its messages again.

It is refused while there is nothing to tell, before the model is known to have received a turn.`,
	run: sessionHistory,
}

func sessionHistory(fs *flag.FlagSet, args []string, out io.Writer) error {
	all := fs.Bool("all", false, "every turn as it happened, also those that a replacement covers")
	fit := fs.Bool("fit", false, "shorten a text that is too long for session replace-context, the oldest turns first")
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	query := url.Values{}
	if *all {
		query.Set("all", "1")
	}
	if *fit {
		query.Set("fit", "1")
	}
	path := "/sessions/" + url.PathEscape(positional[0]) + "/history?" + query.Encode()
	return call(out, http.MethodGet, path, nil)
}

var sessionReplaceContextCommand = command{
	name:    "session replace-context",
	args:    "ID --up-to N [--cost USD] [--usage JSON]",
	summary: `→ {"position"}. Replace what the model sees of a session up to log position N with the text on standard input, such as your own summary, from its next turn on; the log keeps everything.`,
	about: `Read a text from standard input and have it stand for all that happened in session ID up to log position N. Print {"sessionId":"...","position":M}, the position of the context-replaced event it recorded, which holds the text. With a summary from any program:

  hark session history ID > h.json
  jq -r .text h.json | my-model "Summarise this" |
    hark session replace-context ID --up-to $(jq .upTo h.json)

The next turn to start gets a new runtime session that begins with a note that the conversation was replaced and how to search the full history, then the text, then the turns after N as text, then its new messages. A turn that is running goes on unchanged and is one of the turns after N. The text also counts when the runtime later loses its session: hark then starts again from it, not from the whole history. If the first turn on the text fails before the model has surely received it, the next turn gets it again. A fork made afterwards has the replacement too; one made before doesn't. The new session starts with a cold prompt cache.

The session keeps its ID, title and log: message read, events and tui still show every message, and tui adds the line "context replaced".

To try another text, give the same N again: the latest text wins. To undo a replacement, replace it with the conversation itself:

  hark session history --all --fit ID > all.json
  jq -r .text all.json |
    hark session replace-context ID --up-to $(jq .upTo all.json)

The model then gets the conversation back as text, with long command output cut off, and a very long conversation shortened, which the text marks and "shortened":true in all.json tells.

The text may be at most 300 KB (307200 bytes). A longer one is refused, never cut, and nothing changes; the --fit of hark session history shortens what that prints. The text and the turns after it are kept to about 400 KB together. When those turns don't fit, the oldest commands and their output are left out first, then replies before a turn's last one, then all but the start of long messages, and at last whole turns; the text is never cut, and the model is told that something is missing and how to find it in the log.

--cost and --usage say what making the text cost, for the totals of hark session show; without them, context-replaced has "unknown".

It is refused for a blank text; a killed session; a position past the end of the log; one in the middle of a turn, or past a turn that the model may not have received (it failed or was stopped before the model answered) and not past a later one that it did, where the error names the nearest usable one; and one before the end of an earlier replacement. An archived session is accepted, and uses the text once it is unarchived. Of a replacement and a hark session compact, the later one counts: replacing the context makes a compaction that is running or waiting fail, and the session can't be compacted until the model has answered a turn on the new context.`,
	run: sessionReplaceContext,
}

func sessionReplaceContext(fs *flag.FlagSet, args []string, out io.Writer) error {
	upTo := fs.Int64("up-to", 0, "the log position up to which the text replaces the conversation: upTo of hark session history")
	body := map[string]any{}
	fs.Func("cost", "what making the text cost, in `USD` (default: unknown)", func(raw string) error {
		cost, err := strconv.ParseFloat(raw, 64)
		body["costUsd"] = cost
		return err
	})
	fs.Func("usage", "the tokens that making the text used, as `JSON`: {\"inputTokens\",\"outputTokens\",\"cacheReadTokens\",\"cacheCreationTokens\"} (default: unknown)", func(raw string) error {
		body["usage"] = jsontext.Value(raw)
		if !jsontext.Value(raw).IsValid() {
			return errors.New("not JSON")
		}
		return nil
	})
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	if *upTo == 0 {
		return usageError{errors.New("--up-to is required")}
	}
	text, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	if !utf8.Valid(text) {
		return errors.New("the text on standard input is not valid UTF-8")
	}
	body["upTo"], body["text"] = *upTo, string(text)
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/context", body)
}

var sessionKillCommand = command{
	name:           "session kill",
	inSystemPrompt: true,
	args:           "ID",
	summary:        `→ {"killed":[...]}. Stop a session and every session it spawned, for good.`,
	about:          `Kill a session and every session it spawned, directly or not, and print {"sessionId":"...","status":"killed","killed":[...]}, where killed lists the sessions this call killed, the named one first. Each running turn is stopped, its command killed, and the turn ends as interrupted. A killed session refuses messages for good. Killing it again kills nothing and prints "killed":[].`,
	run:            sessionKill,
}

func sessionKill(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/kill", nil)
}

var sessionArchiveCommand = command{
	name:    "session archive",
	args:    "ID",
	summary: `→ {"archived":[...]}. Hide a finished session and its descendants from list; history stays, and unarchive undoes it. Refused while it runs or has messages waiting.`,
	about:   `Archive a session and every session it spawned, directly or not, and print {"sessionId":"...","status":"archived","archived":[...]}, where archived lists the sessions this call archived, the named one first. An archived session is hidden from hark session list, refuses messages and can't act, and the processes its turns left running are killed, but it keeps its history: show, message read and events still work, and hark session unarchive brings it back. A session that's running, or has messages waiting, refuses the whole archive: interrupt it first, or kill it. A session can archive itself from its own turn (run from its own bash, with its HARK_SESSION_TOKEN): that turn doesn't refuse it, but messages waiting and running sessions it spawned still do. Its turn runs on to its end, and only then are its token revoked and its processes killed. A killed session can be archived, which only hides it, and its status stays "killed". Archiving it again archives nothing and prints "archived":[].`,
	run:     sessionArchive,
}

func sessionArchive(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/archive", nil)
}

var sessionUnarchiveCommand = command{
	name:    "session unarchive",
	args:    "ID",
	summary: `→ {"status"}. Bring back one archived session, without its descendants.`,
	about:   `Bring back an archived session and print {"sessionId":"...","status":"idle"}, or "status":"killed" for a killed one. Only the named session comes back; the sessions it spawned stay archived until each is unarchived. Its next turn gets a new HARK_SESSION_TOKEN. On a session that isn't archived it changes nothing.`,
	run:     sessionUnarchive,
}

func sessionUnarchive(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/unarchive", nil)
}

var sessionTitleCommand = command{
	name:    "session title",
	args:    "ID TEXT",
	summary: `→ {"sessionId","title"}. Rename a session.`,
	about:   `Set session ID's title to TEXT and print {"sessionId":"...","title":"..."}. TEXT is one line, not blank, at most 200 characters; one that starts with - goes after --. Any caller may title any session, a killed or archived one too. Each call records a session-titled event, {"sessionId","title"}, even when the title is the same, since its metadata names who set it: the actor (user or session:<id>) and the client (HARK_CLIENT, else "none"). The latest session-titled is the title session list and show print; hark events ID --type session-titled has them all.`,
	run:     sessionTitle,
}

func sessionTitle(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 2)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/title", map[string]string{"title": positional[1]})
}

var sessionInterruptCommand = command{
	name:           "session interrupt",
	inSystemPrompt: true,
	args:           "ID",
	summary:        `→ {"interrupted"}. Stop a session's running turn; its queued messages start the next one.`,
	about:          `Interrupt a session's running turn and print {"sessionId":"...","interrupted":true}: its command is killed and the turn ends as interrupted. Pending messages stay and start the next turn. If Claude may not have received the interrupted turn's messages, it is told them with the next message, marked as stopped and not to be carried out unless the new messages ask for it. On an idle session it changes nothing and prints "interrupted":false.`,
	run:            sessionInterrupt,
}

func sessionInterrupt(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/interrupt", nil)
}

func call(out io.Writer, method, path string, body any, options ...client.Option) error {
	c, err := connect(options...)
	if err != nil {
		return err
	}
	response, err := c.Call(context.Background(), method, path, body)
	if err != nil {
		return err
	}
	_, err = out.Write(response)
	return err
}

var sessionSubscribeCommand = command{
	name:    "session subscribe",
	args:    "ID [EVENTS]",
	summary: `→ {"sessionId","subscriber","events"}. From a session: get ID's events as messages (default: every turn end).`,
	about:   `Subscribe the calling session (run from a session's bash, with its HARK_SESSION_TOKEN) to session ID's events, and print {"sessionId","subscriber","events"}. Each event of ID in the list reaches the subscriber as a message from "session:<ID>" whose text is a short JSON notice, {"type","reason","errors","durationMs","tokens"} (the last two as in session new) for turn-ended and {"type","by"} (the actor) for session-killed and session-archived; hark events has the whole event. EVENTS is a comma-separated list of turn-ended (every turn's end), turn-ended:completed, turn-ended:interrupted, turn-ended:error, session-killed and session-archived, and defaults to turn-ended. It replaces the caller's list for ID, recorded as a subscribed event, {"sessionId","subscriber","events"}; the same list again records nothing. A spawner is subscribed to its child's turn-ended when the child is created (see session new). Events the subscriber caused itself are sent too. A subscriber killed or archived before the event never gets it, even once unarchived. It is refused from outside a session, where nothing could be delivered; for the caller itself; for a killed or archived ID; and when it would close a loop, because the caller's events already reach ID, directly or through other subscriptions, so their notices would start each other's turns forever. The error names that chain. So a child can't subscribe to a spawner subscribed to it.`,
	run:     sessionSubscribe,
}

func sessionSubscribe(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, -1)
	if err != nil {
		return err
	}
	if len(positional) < 1 || len(positional) > 2 {
		return usageError{fmt.Errorf("want 1 or 2 arguments, got %d", len(positional))}
	}
	body := map[string]any{}
	if len(positional) == 2 {
		body["events"] = strings.Split(positional[1], ",")
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/subscribe", body)
}

var sessionUnsubscribeCommand = command{
	name:    "session unsubscribe",
	args:    "ID",
	summary: `→ {"unsubscribed"}. From a session: stop getting ID's events, a child's turn ends included.`,
	about:   `Unsubscribe the calling session (run from a session's bash, with its HARK_SESSION_TOKEN) from session ID's events, and print {"sessionId":"...","unsubscribed":true}, recorded as an unsubscribed event, {"sessionId","subscriber"}. None of ID's events reach the caller after it, not even a notice due but not yet sent. Without a subscription it changes nothing and prints "unsubscribed":false. It is refused from outside a session.`,
	run:     sessionUnsubscribe,
}

func sessionUnsubscribe(fs *flag.FlagSet, args []string, out io.Writer) error {
	positional, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(positional[0])+"/unsubscribe", nil)
}
