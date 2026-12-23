package main

const topHelp = `hark schedule: message a new or existing session later: at a time, or once a check command passes

Usage: hark schedule <command> [args]

A schedule fires once, and add makes two independent choices:

  when   --at TIME, or --every INTERVAL --check CMD: run a shell command every
         INTERVAL, with no model involved, until it passes
  who    a fresh session, titled NAME, or with --session ID an existing one

Wake an existing session when the follow-up needs what it already knows; start
a fresh one when the text stands alone. After a long wait an old session's
prompt cache has expired, so waking it rereads its whole context at full price.
A fresh session starts with no context, so the text must hold everything it
needs.

A schedule is a systemd user timer and service, hark-schedule-NAME.timer and
.service, in $XDG_CONFIG_HOME/systemd/user (else ~/.config/systemd/user), which
hold everything add was given. One with a check also has hark-schedule-NAME.json
next to them, with the last check's result. Nothing else is kept, and only
hark-schedule-* files are ever touched. Once the message is sent, the schedule
removes itself. The server is not involved in scheduling. hark and hark-schedule
must be on the service's PATH: ~/.local/bin:/usr/local/bin:/usr/bin:/bin. A
schedule survives a reboot, and a time missed while the machine was off fires at
the next start.

It uses the default server ($XDG_RUNTIME_DIR/hark.sock), whatever HARK_SERVER
the caller had when it scheduled. A fresh session is a top-level one, with no
spawner: nobody is told when it starts or ends, it just appears in hark session
list. If a session was created but couldn't be sent the text, it is killed
before the retry.

If the server is down when a schedule fires, the run is retried every 30
seconds: with --at up to 12 attempts (about 6 minutes), after which the schedule
stays and list shows it as overdue; with --check until the message is sent. See
journalctl --user -u hark-schedule-NAME.service.

A schedule whose session was killed removes itself, with nothing sent. An
archived session refuses messages, but can be unarchived, so sending to one is
retried just as when the server is down.

Commands
  add NAME (--at TIME | --every INTERVAL --check CMD [--for DURATION])
      [--session ID | --cwd DIR --model M --effort E] (--stdin | TEXT)
  list
  cancel NAME
  run NAME, probe NAME  used by the service and by add; don't call them yourself

Output is JSON. Errors go to stderr as "error: ..." with exit 1, usage errors
with exit 2. Run hark schedule <command> --help for details.
`

var cmdHelp = map[string]string{
	"add": `hark schedule add NAME (--at TIME | --every INTERVAL --check CMD [--for DURATION])
                       [--session ID | --cwd DIR --model M --effort E]
                       (--stdin | TEXT)

Send TEXT once, at TIME or when CMD passes, to a fresh session or to session ID.
A crash while it is being sent can deliver it twice.
Prints {"name","at","unit"}, or with --check {"name","state","every","deadline",
"unit"}, where state is "pending", or "passed" when CMD passed at once.

  NAME       lowercase letters, digits and hyphens, at most 40
  --at       a systemd calendar time, such as '2026-12-21 09:00' (see man
             systemd.time). It must be valid and in the future, and one point in
             time: a recurring time such as 'Mon 09:00' is refused.
  --every    how often to run the check, such as 5min or 2h, at least 1min; for
             --check. Time the machine sleeps doesn't count. The first run after
             add, and after a reboot, comes within 5 minutes.
  --check    a command for bash -c, such as 'test -s /tmp/build/result'. It fires
             once, when CMD passes; it doesn't repeat after that.
  --for      how long to keep checking, such as 12h (default 7d). The deadline is
             fixed when the schedule is added.
  --session  message this existing session instead of starting a fresh one. From a
             session, --session "$HARK_SESSION_ID" is yourself; it is never
             assumed. Not with --model or --effort.
  --cwd      the fresh session's working directory, and the check's (default: the
             current directory). With --session, only with --check.
  --model    passed to hark session new --model
  --effort   passed to hark session new --effort
  --stdin    read TEXT from standard input, exactly as given
  TEXT       the message, if not --stdin

CMD's exit code says how it went:
  0          passed: TEXT is sent, with what CMD printed, and the schedule is
             removed
  1          not yet: it runs again after INTERVAL
  any other  the check is broken: nothing is sent, it keeps trying, and list
             shows "failing". So does a run of over a minute, which is stopped
             and counts as 124.
A command that exits with 1 on an error looks like "not yet"; its error output
is in list's lastCheck.

add runs CMD once itself, in the service's environment: its PATH
(~/.local/bin:/usr/local/bin:/usr/bin:/bin), and none of the caller's variables.
If it passes, TEXT is sent at once; if it is broken, add is refused with its
error. Of long output only the start and the end are sent (16 KB, and 4 KB of
error output).

At the deadline CMD runs a last time. If it still doesn't pass, session ID is
told that the schedule gave up, with the last exit code and output, and the
schedule is removed. Without --session no session starts: checking stops, and
list shows "expired" until you cancel it.

A message to an existing session, and any after a check, starts by naming
hark schedule NAME, since hark records it as from the user. A fresh session at
TIME is sent TEXT alone.

Refused, with nothing written: an invalid name, time, interval or cwd, a time
not in the future, empty text, a NAME that already exists, a broken check, and a
session that is unknown, killed or archived. So are a TEXT and CMD over 120,000
bytes together once encoded, about 85 KB of plain text. --session needs the
server running.
`,
	"list": `hark schedule list

Print a JSON array of the schedules, each {"name","state","at","cwd","model",
"effort","session","every","check","deadline","lastCheck"}. What a schedule
doesn't have is "". lastCheck is {"exitCode","error"}, error being the last
check's error output, or null for one with --at. The text is not shown.

state, with --at:
  pending      the time is still to come
  overdue      the time has passed but the units are still there: the run is
               retrying (the server is down, or the session archived) or has
               failed. Cancel it, then add it again if it is still wanted.
  unknown      systemd-analyze failed
state, with --check:
  pending      not passed yet; if lastCheck.error isn't empty, the check may
               really be failing with exit code 1
  failing      the last check was broken (neither 0 nor 1); it keeps trying
  undelivered  the check passed, or gave up, and the message isn't sent yet: the
               server is down or the session archived. It is retried every 30
               seconds.
  overdue      the deadline is over 10 minutes past and the last check never
               ran: the service can't run. After a start with the machine off at
               the deadline, first give it 5 minutes. Then cancel it, and add it
               again if it is still wanted.
  expired      the deadline passed and nothing was started; cancel it

journalctl --user -u hark-schedule-NAME.service shows the runs.
`,
	"cancel": `hark schedule cancel NAME

Disable the timer, stop the service (so a running check or a pending retry can't
fire) and remove the files of hark-schedule-NAME. Prints {"name","cancelled"}.
Fails if there is no such schedule.
`,
	"run": `hark schedule run NAME

Run by the schedule's service, which passes the schedule in the HARK_SCHEDULE
environment variable. Without a check it sends the text, and the service then
cancels the schedule: with hark message send to the schedule's session, or to a
new one from hark session new with the options and --title NAME, which it kills
if the send fails. With a check it runs that first, records the result, and
sends and removes the schedule only when it is done. It fails when a message
couldn't be sent, so the service retries.
`,
	"probe": `hark schedule probe NAME

Run by add, in a transient unit with the service's name and environment, which
passes the schedule in HARK_SCHEDULE. Prints {"session","lastCheck"}: the
status of the schedule's session on the service's server, and the result of
running its check once. It sends and writes nothing.
`,
}
