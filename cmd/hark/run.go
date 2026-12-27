package main

import (
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"slices"
)

var runCommand = command{
	name:    "run",
	args:    "--session ID --after turn-ended [--hold-next-turn] -- COMMAND [ARGS...]",
	summary: `→ {"runId","position"}. Have the server run a command once session ID's turn has ended, for what can't be done while it runs, such as forking yourself.`,
	about: `Have the hark server run COMMAND once session ID's running turn has ended, and print {"sessionId":"...","runId":"...","position":N} at once, where N is the log position of the run-requested event it recorded. With no turn running the command starts straight away. It starts however the turn ends: completed, failed or interrupted, also by a kill. A turn that is just about to start counts as running. A killed or archived session ID is refused.

A session's own command always runs during its turn, so this is how an agent does something to itself that has to wait for the turn's end:

  hark run --session "$HARK_SESSION_ID" --after turn-ended --hold-next-turn -- hark session fork --title "Try plan B" "$HARK_SESSION_ID"

By default the session's next turn doesn't wait for the command, so the two may run at once. With --hold-next-turn it starts only once the command is done, and messages wait until then. Use it for a command that needs the session to be between turns, such as session fork, and keep the command short: after 30 seconds it is stopped and recorded as failed, and the turn starts. A command that waits for the held session's reply would never get it. Without --hold-next-turn a command has no time limit. Commands that wait for the same turn start together and run side by side.

COMMAND is a program with its arguments, not a shell line, so $VARIABLES in it are expanded by your shell, now. For a shell line, or variables of its own, use bash -c with single quotes; this one tells the session that asked when it failed:

  hark run --session "$HARK_SESSION_ID" --after turn-ended -- bash -c './nightly.sh || hark message send --session "$HARK_SESSION_ID" "nightly.sh failed"'

It runs on the server's machine, in the directory you call this from (over TCP, an http:// HARK_SERVER, in the server's home), with nothing on standard input, and with the server's environment, not yours, plus HARK_SERVER, HARK_RUN_ID, the run's ID, HARK_MAX_OUTPUT, the server's max-output in bytes, HARK_CONFIG, its hark.toml, not set when it started without one, HARK_CONFIG_DIR, the directory for settings files, and HARK_CONFIG_FILES, the names of the *.toml files that the server has seen there, with a colon between them. Asked for by a session, it acts as that session: it has its HARK_SESSION_ID, a HARK_SESSION_TOKEN and its HARK_PARENT_ID, goes through the same middleware as its bash, and is stopped, or never started, once that session is killed or archived. Asked for from anywhere else, it acts as the user, with none of those variables and no middleware. Killing or archiving session ID itself doesn't stop a command that another asked for.

The session isn't told of the command and nothing is added to its conversation. hark tui shows it waiting, running, then done or failed. In the log, run-requested, {"sessionId","runId","after","holdNextTurn","command":[...],"cwd"}, is followed by run-started, {"sessionId","runId"}, and run-ended, {"sessionId","runId","exitCode","error","stdout","stderr"}. exitCode is "none" when hark stopped the command or never started it, and error then says why; otherwise error is "none". Each output is cut to its start and end over the server's max-output (30 KiB by default), and the whole of a cut one is saved to a file on the server's machine, which the output names; a stopped command's output is lost. To wait for the end, in bash:

  run=$(hark run --session ID --after turn-ended -- make report)
  while read -r end; do
    [[ $end == *$(jq -r .runId <<<"$run")* ]] && break
  done < <(timeout 600 hark events ID --type run-ended --since "$(jq .position <<<"$run")" --follow)
  jq .data <<<"$end"

A command that waits still runs after a server restart. One that was running when the server stopped is recorded as failed and never run again.`,
	run: runRun,
}

func runRun(fs *flag.FlagSet, args []string, out io.Writer) error {
	session := fs.String("session", "", "the `ID` of the session whose turn the command waits for")
	after := fs.String("after", "", "what the command waits for: `turn-ended`, the only moment there is")
	hold := fs.Bool("hold-next-turn", false, "start the session's next turn only once the command is done, or after 30 seconds")
	var words []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, words = args[:i], args[i+1:]
	}
	positional, err := parse(fs, args, -1)
	switch {
	case err != nil:
		return err
	case len(positional) > 0:
		return usageError{errors.New("put -- before the command to run")}
	case *session == "":
		return usageError{errors.New("--session is required")}
	case *after == "":
		return usageError{errors.New("--after is required: turn-ended")}
	case len(words) == 0:
		return usageError{errors.New("a command to run is required, after --")}
	}
	cwd, err := requestCwd("")
	if err != nil {
		return err
	}
	return call(out, http.MethodPost, "/sessions/"+url.PathEscape(*session)+"/runs", map[string]any{
		"after":        *after,
		"holdNextTurn": *hold,
		"command":      words,
		"cwd":          cwd,
	})
}
