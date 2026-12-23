---
name: hark-schedule
description: "How to have a hark session started or woken later with hark schedule: at a time, such as a cost check on Monday, or once a check command passes, such as a build being done. Use it when the user wants something done at a later time, when you should check something later, or when you must wait for something outside hark."
---

`hark schedule` sends a message once, later: at a time (`--at`), or when a shell
command passes (`--every` and `--check`). It goes to a fresh session, or to an
existing one (`--session`). It is a systemd user timer, so it fires even when no
session is open, and a time missed while the machine was off fires at the next
start. Run `hark schedule add --help` for the details.

    hark schedule add NAME --at '2026-12-21 09:00' --model sonnet --effort medium --stdin <<'BRIEF'
    ...the brief...
    BRIEF
    hark schedule add NAME --every 5min --check 'test -s /tmp/build/result' --session "$HARK_SESSION_ID" 'The build is done: go on with the release notes.'
    hark schedule list
    hark schedule cancel NAME

NAME is a short slug (lowercase letters, digits, hyphens) and is unique.

## Wake a session, or start a fresh one

- **Wake one** (`--session`) when the follow-up needs what the session already
  knows. To be woken yourself, pass `--session "$HARK_SESSION_ID"`, then end your
  turn: waiting costs nothing. Without `--session` a fresh session starts.
- **Start a fresh one** when the brief stands alone. After a long wait the old
  session's prompt cache has expired, and its whole context is reread at full
  price.

## When it fires

- `--at` is a systemd calendar time in the machine's time zone and in the
  future. Convert "Monday morning" to a date yourself, after checking today's
  date.
- `--check` is any shell command. Exit code 0 means passed: the message is sent
  with what the command printed. 1 means not yet. Anything else means the check
  is broken: `add` refuses it, and later `list` shows `failing`.
- Many programs also exit with 1 on an error, which looks like "not yet". Make
  the check exit with another code then, or look at `lastCheck` in `list`.
- The check runs without your environment: only the service's PATH, and
  `--cwd` as its directory. Use absolute paths.
- Pick the longest `--every` that is soon enough. It stops after `--for`
  (default 7d): a session it was to wake is told, and otherwise `list` shows
  `expired`, so tell the user and cancel it.

## The brief for a fresh session

- It starts with no context: it doesn't know you, this conversation or the
  user's goal. The brief must stand alone: what to do and why, the facts it
  needs (paths, session ids, baselines, dates), what it may and may not do, and
  what reply the user wants. Say if it is read-only. Don't write "continue" or
  "as before".
- Give it `--cwd` where the work is, and prefer a cheaper `--model` and
  `--effort` (such as sonnet, medium) unless the task needs more.
- It is top-level: you aren't told when it starts or ends. It just appears in
  `hark session list`, and its reply is for whoever reads it, so say in the
  brief where the result should go.

## Either way

- Send a longer text with `--stdin` and a quoted heredoc: no quoting or escaping
  of the text is needed.
- It uses the default server (`$XDG_RUNTIME_DIR/hark.sock`), whatever
  `HARK_SERVER` you had.
- If the server is down when it fires, or the session is archived, sending is
  retried: for about 6 minutes with `--at`, and with `--check` until it is sent,
  shown as `undelivered`. A schedule that `list` shows as `overdue` won't be
  retried much longer, or can't run: tell the user, don't leave it.
- Afterwards, tell the user when it will run or what it waits for, the NAME, and
  that `hark schedule cancel NAME` cancels it. The schedule removes itself after
  it fires.
