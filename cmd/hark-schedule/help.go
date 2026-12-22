package main

const topHelp = `hark schedule: start a hark session later, with systemd user timers.

Usage: hark schedule <command> [args]

A schedule is a systemd user timer and service, hark-schedule-NAME.timer and
.service, in $XDG_CONFIG_HOME/systemd/user (else ~/.config/systemd/user). The
text, the working directory, the model and the effort live inside the service,
so nothing else is kept. When the timer fires, the service starts a fresh
session titled NAME with hark session new, sends it the text, then removes the
schedule.
It is always a fresh session, never a resumed one: a resumed session has a cold
prompt cache. The server is not involved in scheduling, and hark must be on
PATH (~/.local/bin is added) when the timer fires. A timer missed while the
machine was off fires at the next start.

The session goes to the default server ($XDG_RUNTIME_DIR/hark.sock), whatever
HARK_SERVER the caller had when it scheduled. It is a top-level session, with
no spawner: nobody is told when it starts or ends, it just appears in hark
session list. The service starts after hark.service (if you have that unit),
without starting it. If a run fails, such as when the server isn't up yet, it
retries every 30 seconds, up to 12 attempts within 20 minutes (about 6
minutes), each attempt limited to 1 minute. A session that was created but
couldn't be sent the text is killed before the retry. After the retries the
schedule stays, and hark schedule list shows it as overdue; see journalctl
--user -u hark-schedule-NAME.service, then cancel it.

The session starts with no context, so the text must hold everything it needs.
Only hark-schedule-* units are ever touched.

Commands
  add NAME --at TIME [--cwd DIR] [--model M] [--effort E] (--stdin | TEXT)
  list
  cancel NAME
  run NAME              used by the service; don't call it yourself

Output is JSON. Errors go to stderr as "error: ..." with exit 1, usage errors
with exit 2. Run hark schedule <command> --help for details.
`

var cmdHelp = map[string]string{
	"add": `hark schedule add NAME --at TIME [--cwd DIR] [--model M] [--effort E] (--stdin | TEXT)

Schedule a fresh session that starts at TIME and is sent TEXT as its first
message. Prints {"name","at","unit"}.

  NAME      lowercase letters, digits and hyphens, at most 40
  --at      a systemd calendar time, such as '2026-12-21 09:00' or
            'Mon 09:00' (see man systemd.time). It must be valid and in the
            future, and one point in time: a recurring time such as 'Mon 09:00' is
            refused.
  --cwd     the session's working directory (default: the current directory)
  --model   passed to hark session new --model
  --effort  passed to hark session new --effort
  --stdin   read TEXT from standard input, exactly as given
  TEXT      the first message, if not --stdin

Refused, with nothing written: an invalid name, time or cwd, a time not in the
future, empty text, and a NAME that already exists.
`,
	"list": `hark schedule list

Print a JSON array of the schedules, each {"name","state","at","cwd","model",
"effort"}. The text is not shown. state is "pending", "unknown" when systemd-analyze fails, or "overdue" when the
time has passed but the units are still there: the run is retrying or has
failed (see journalctl --user -u hark-schedule-NAME.service). Cancel an
overdue schedule, then add it again if it is still wanted.
`,
	"cancel": `hark schedule cancel NAME

Disable the timer, stop the service (so a pending retry can't fire) and
remove both unit files of hark-schedule-NAME. Prints
{"name","cancelled"}. Fails if there is no such schedule.
`,
	"run": `hark schedule run NAME

Run by the schedule's service, which passes the schedule in the HARK_SCHEDULE
environment variable: runs hark session new with the options and --title NAME,
and sends the text with hark message send --stdin. If the send fails, it kills the new
session and fails, so the service retries. The service then cancels the
schedule.
`,
}
