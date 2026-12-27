package main

const help = `hark titler: name sessions from their users' messages, with any LLM command.

Usage: hark-titler [--llm CMD] [--schedule LIST] [--prompt FILE] [--state FILE]
                   [--config FILE]
       hark-titler --print-prompt

A long-running event subscriber, meant to run as a systemd user service (see
doc/examples/hark-titler.service). It follows turn-ended events for every
session and, when a session's Nth turn completes for N in the schedule, asks
CMD for a title and sets it with hark session title. N counts the session's
completed turns; interrupted and failed ones don't count.

It titles only a session with no title, or one whose title was last set by
hark-titler (the session-titled event's client). A title set by anyone else,
such as the user or a spawner, is never changed. Killed and archived sessions are skipped. If CMD's
title is the current one, nothing is recorded.

Settings are the flags below, or the same names without the dashes in
titler.toml, with schedule as a list, [1, 2, 4, 8], and absolute paths; a flag
wins over the file. It is read at start: restart to apply a change. A mistake in
it is refused, and so are settings that are left in a [titler] table of
hark.toml, where they once were. doc/examples/titler.toml has every setting. It
also takes

  server = "http://100.x.y.z:7070"   the server, when HARK_SERVER isn't set
  extra-path = ["/abs/bin"]          directories added at the end of CMD's PATH

  --llm CMD        required, here or in the file. Run with sh -c, given the prompt on stdin; the
                   first non-empty line of its stdout is the title, with
                   surrounding quotes, whitespace and a trailing period
                   removed, cut to 200 characters. A failure, a timeout (2
                   minutes) or empty output is logged and the turn skipped.
                   CMD gets the environment without HARK_SERVER_TOKEN,
                   HARK_SESSION_TOKEN and CREDENTIALS_DIRECTORY. Example: 'claude -p --model haiku'.
  --schedule LIST  the turns to title at, comma-separated (default 1,2,4,8).
  --prompt FILE    the prompt template. Default: $XDG_CONFIG_HOME/hark/titler.md
                   (else ~/.config/hark/titler.md) if it exists, else the
                   built-in one. Read at start: restart to change it.
  --state FILE     where the position of the last event handled is kept.
                   Default: $XDG_STATE_HOME/hark/titler.pos (else
                   ~/.local/state/hark/titler.pos).
  --config FILE    the file to read instead of
                   $XDG_CONFIG_HOME/hark/titler.toml, else
                   ~/.config/hark/titler.toml.
  --print-prompt   print the built-in prompt template and exit.

The prompt is a Go text/template with these fields:
  {{.Title}}        the current title, empty if the session has none
  {{.Messages}}     the user's messages up to that turn, oldest first, each cut
                    to 500 characters; past 16, the first and the last 15
  {{.Turn}}         the turn number N
Only messages from the user are given, not the agent's replies.

On a restart it resumes after the saved position, so no event is handled
twice. With no saved position it starts at the end of the log: it never titles
past turns, though a session that existed before is still titled when one of
its later turns is on the schedule.

It uses HARK_SERVER and HARK_SERVER_TOKEN like hark, with the client label
hark-titler, and ignores HARK_SESSION_TOKEN. Without HARK_SERVER_TOKEN, the
token is the systemd credential hark-server-token. Each title it sets prints a line
{"sessionId","turn","title"}; logs go to stderr. It exits on SIGINT or
SIGTERM, and with status 1 when the server can't be reached at start or a
request fails, so a service manager restarts it from the saved position.
Usage errors, and mistakes in the file, exit 2.
`
