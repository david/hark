---
name: hark-schedule
description: "How to have a hark session started later, such as a cost check on Monday, with hark schedule. Use it when the user wants something done at a later time, or when you should check something later."
---

`hark schedule` starts a fresh session at a time you choose and sends it a
brief. It is a systemd user timer, so it fires even when no session is open,
and a time missed while the machine was off fires at the next start. Run
`hark schedule --help` for the details.

    hark schedule add NAME --at '2026-12-21 09:00' --model sonnet --effort medium --stdin <<'BRIEF'
    ...the brief...
    BRIEF
    hark schedule list
    hark schedule cancel NAME

- NAME is a short slug (lowercase letters, digits, hyphens) and is unique.
  `--at` is a systemd calendar time in the machine's time zone and in the
  future. Convert "Monday morning" to a date yourself, after checking today's
  date.
- The session starts with no context: it doesn't know you, this conversation
  or the user's goal. The brief must stand alone: what to do and why, the
  facts it needs (paths, session ids, baselines, dates), what it may and may
  not do, and what reply the user wants. Say if it is read-only.
- It always runs in a fresh session, never in a resumed one, so don't write
  "continue" or "as before".
- Give it `--cwd` where the work is, and prefer a cheaper `--model` and
  `--effort` (such as sonnet, medium) unless the task needs more.
- Send the brief with `--stdin` and a quoted heredoc: no quoting or escaping
  of the text is needed.
- The session goes to the default server (`$XDG_RUNTIME_DIR/hark.sock`),
  whatever `HARK_SERVER` you had, and it is top-level: you aren't told when
  it starts or ends. It just appears in `hark session list`, and its reply is
  for whoever reads it, so say in the brief where the result should go.
- If the server is down when it fires, the run retries for about 6 minutes.
  After that the schedule stays and `hark schedule list` shows its state as
  `overdue`: tell the user, don't leave it.
- Afterwards, tell the user when it will run, the NAME, and that
  `hark schedule cancel NAME` cancels it. The schedule removes itself after
  it fires.
