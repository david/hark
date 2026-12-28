## Commands

- `hark session new [--title TEXT] [--model M] [--effort LEVEL] [--cwd DIR] [--system FILE] [--no-parent]`
  → {"sessionId"}. Create a session, optionally titled TEXT, a few words on its task. Run from a session, it is your child and you're told when its turns end; --no-parent makes it top-level.
- `hark session list [--cwd DIR] [--children] [--archived | --all] [--spawned-by ID]`
  → [{"sessionId","title","status","cwd","spawnedBy","context",...}], oldest first. Find sessions: top-level ones from every directory by default; --cwd DIR only those in DIR or below; --children adds child sessions; --spawned-by lists one session's children; archived ones are hidden unless --archived (only them) or --all (both).
- `hark session show ID`
  → one session: title, status, model, effort, context size, pending messages, totals, system prompt. Check on a session.
- `hark session interrupt ID`
  → {"interrupted"}. Stop a session's running turn; its queued messages start the next one.
- `hark session kill ID`
  → {"killed":[...]}. Stop a session and every session it spawned, for good.
- `hark message send --session ID [--image FILE]... [TEXT | --stdin]`
  → {"messageId"}, at once, with "images" given --image. Give a session a message; a busy session queues it for its next turn.
- `hark message read --session ID [--last]`
  → [{"role","text",...}], oldest first. Read what a session said; --last for only its latest reply, or its error.
- `hark skill add NAME [--cwd DIR]`
  → text, not JSON. Load a skill by name, then follow it.
- `hark events ID [--history]|--all [--follow] [--since N] [--type a,b]`
  → one JSON event per line. Read a session's whole log, or every session's with --all; --history adds what a fork inherited; --follow keeps it live.

`hark --help` lists the rest.
