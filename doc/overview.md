# hark overview

hark is a micro agent harness. A server runs agent sessions. Everything is
driven through the `hark` CLI or its HTTP API. Humans, scripts and agents use
the same interface.

This file holds what every change must respect: the principles, the map, the
invariants, the decisions whose reasons must not be lost, and the terms.

What hark does is stated by the end-to-end tests
(`cmd/hark/testdata/script`, `cmd/hark-worktree/testdata/script`, `cmd/hark-schedule/testdata/script`,
`cmd/hark-titler/e2e_test.go`, `cmd/hark-compactor/e2e_test.go`, `release/testdata/script`) and by
each command's `--help`, which is complete. Planned work is in GitHub issues
(github.com/david/hark/issues).

## Principles

- **Client/server.** A long-running server owns sessions, the event log and
  connections. The CLI is a thin client. Shell commands control everything, but
  the HTTP API also serves UIs.
- **One tool: `bash`.** The agent inside hark sees exactly one tool. There is no
  code mode and there are no tool schemas. Every capability is an executable on
  PATH, `hark` itself included.
  - Bash, not Python: the CLI is the interface, Python is still reachable via
    `python3 -`, models are best at shell, and humans and agents drive hark the
    same way.
- **The event log is the source of truth.** hark is event-sourced. It never
  depends on a runtime's own storage.
- **Plug in, don't build in.** Extension points are executables: middleware,
  event subscribers, and (later) runtimes. There is no plugin loader.
- **Primitives only.** hark provides primitives. Richer UIs and policies are
  built on top of them, outside hark. This binds hark, not programs built on
  it: `hark tui` is one, a convenient TUI in its own binary that uses only
  the HTTP API.
- **The harness controls itself through the CLI,** with no extra code.
  Policies are event subscribers: programs that read
  `hark events --all --follow` and run hark commands.
- **JSON-only CLI.** Every command prints JSON, for `jq` and for programs
  built on top. The few exceptions are [below](#json-only-cli).

## Architecture

```
 human / script / UI / other agent
          │  hark CLI  or  curl
          ▼
 ┌───────────────── hark server run ──────────────────┐
 │ HTTP API (Unix socket, TCP)     SSE streams        │
 │ command handlers (Parse → Decide → Append)         │
 │ event store (SQLite) → in-process broadcast        │
 │ process manager (agent loop reacting to events)    │
 │ Runtime: Claude Code (one `claude` per session),   │
 │   bash served to it over its control channel (MCP) │
 │ bash executor: middleware chain → hark mw exec     │
 │ MCP client connections (for `hark mcp`)            │
 └────────────────────────────────────────────────────┘
```

The server serves plain HTTP on a Unix socket, and optionally on TCP. Each
command is a handler that parses the request, decides on the events from the
facts it read, and appends them. The event store is SQLite; after each commit
the server broadcasts the new events in-process, to SSE streams and to the
process manager. The process manager runs a session's turns on its runtime,
Claude Code, which runs the agent loop and calls hark's one tool, `bash`.
hark runs each call through the middleware chain, with `hark mw exec` innermost.
The MCP client connections are
planned.

| Area | Where |
|---|---|
| The CLI and its help | `cmd/hark` |
| HTTP API, SSE, socket and TCP, auth | `server`, `client` |
| A session's events as a conversation, for every client | `client/conversation` |
| Event store, facts, actors, tags, the images messages carry | `core` (SQLite, sqlc, goose: `migrations`) |
| Event types and their property types | `events` |
| Commands, one slice each | `sessions/*`, `messages/*`, `turns/*` |
| Turns, the process manager, queued messages, session tokens, checkpoints, compactions | `loop` |
| Runtimes | `runtimes`, `runtimes/claudecode`, `runtimes/scripted` |
| Raw stream-json archive | `rawlog` |
| The bash tool, middleware, `hark mw exec`, `hark mw run` | `executor` |
| The base prompt, instruction files, skills, the system prompt and its template (`system-prompt.md` next to `hark.toml`) | `prompt` |
| `hark.toml`: the server's tables | `config` |
| A program's own table of `hark.toml` under its flags, the token credential | `settings` |
| Skills shipped with hark; copied by hand to `~/.agents/skills`, and in no release | `skills` |
| The systemd user units, and an example `hark.toml` and `tui.toml` with every setting | `doc/examples` |
| `hark tui` | `cmd/hark-tui` |
| `hark worktree` | `cmd/hark-worktree` |
| `hark schedule` | `cmd/hark-schedule` |
| `hark-titler`, a policy that names sessions | `cmd/hark-titler` |
| `hark-compactor`, a policy that compacts sessions | `cmd/hark-compactor` |
| The release archives, their licences, and the installer in them, `install.sh` | `release` |
| Test helpers: fake `claude`, servers, stores | `harktest` |

### Language and binary

- Go. One binary is both client and server.
- Fast CLI startup matters, because agents call `hark` constantly.
- `hark` never links a TUI or markdown library, so it stays fast to start.
  The TUI is a separate binary, `hark-tui`, run as `hark tui`. A test
  checks that `hark`'s dependencies include neither. `hark-worktree`, run as
  `hark worktree`, is another separate binary, and so are `hark-schedule`,
  `hark-titler` and `hark-compactor`.
- Clients of hark (`hark tui`, and later a phone app) build on `client` and
  `client/conversation`, which use only the standard library: no server code
  and no UI. `hark-tui` uses nothing else from hark, `hark-titler` and
  `hark-compactor` only `client` and `settings`, and `hark-worktree` nothing at all. `cmd/hark/boundaries_test.go` holds these rules.

## Invariants

### One tool

The agent inside hark has exactly one tool, `bash`. Never add other tools,
such as read, write or edit. A helper, if one is ever needed, is an
executable on PATH.

### Prompt cache

A session's system prompt and its tool definition are fixed for its lifetime:
nothing in the system prompt changes during a session.

- The instruction files' text and the skill catalog are snapshots taken at
  session creation, so they are allowed. When a file a session loaded
  changes, or its skill catalog does, the news reaches it as a message,
  never as a change to its prompt.
- The system prompt holds no timestamps, session IDs or other changing data.
  Those travel in env vars or user messages.
- The user's system prompt template (`system-prompt.md`) renders once, at
  session creation, and only from fields fixed for the session's life
  (top-level or child, runtime, model, effort, cwd). A field that changed
  would bust the cache. `--system` stays outside the template, appended last,
  so it can't be lost or parsed as template code.
- There is one fixed `bash` schema, and middleware never changes it.
- The conversation is append-only: notices (a child's turn ended, it was
  killed, …) arrive as new messages and never rewrite earlier ones.
- Changes that bust the cache (model, effort or thinking level, a runtime
  restart with a different prompt, a compaction) are explicit and recorded in the event
  log.

A test holds this (`runtimes/claudecode`).

### JSON-only CLI

- The CLI is a thin HTTP client. `curl` and the CLI are interchangeable.
- CLI output is JSON only. Errors go to stderr as `error: …` with exit 1, or
  exit 2 for usage errors.
- The exceptions: `--help`, the middleware protocol of `hark mw exec` and
  `hark mw run`, `hark context add` and `hark skill add`, whose text is read
  by the agent, and external commands (`hark-<name>` on PATH, run as
  `hark <name>`), whose output is their own.
- A human-readable view is a program built on top.
- Help is written for agents, who read it, not the user, and it discloses in
  three levels, each naming the next: `hark --help` gives one line per group
  and per external command (at most 30 lines); `hark GROUP --help` gives each
  command's synopsis, output shape and when to use it; `hark GROUP CMD --help`
  is the complete contract. That keeps the base prompt short, and an agent
  reads only the level it needs. So that the levels stay that way:
  - A command's summary starts with its output shape (`→ {...}`), when it
    prints one, and says when to use it.
  - Every detail is stated at some level: a command's own `--help` holds its
    contract, and what applies to every command (output, errors, the
    environment) is in `hark --help`. Nothing documented is dropped.
  - A new group gets a one-line summary that says when to use it.
  - A `hark-NAME` program's `--help` starts with `hark NAME: <summary>`,
    the line `hark --help` lists.
  - `prompt/base.md` holds how to work in hark, never a command list: a
    top-level session's commands block is generated from the commands marked
    `inSystemPrompt`, with the same synopses and summaries as their help.
  - By default a child is told it can't create sessions and gets no commands
    or subagents block: its spawner's rules are enough to finish its task.
    A user's `system-prompt.md` can redefine that.

### Event sourcing

The event log is the source of truth. hark never depends on a runtime's own
storage. The details of defining events are in the `event-modeling` skill.

- One global events table. No per-aggregate streams.
- Events are tagged `entity:id`, for example `session:<id>`, `message:<id>`.
  Tags come only from the event's own properties.
- A reference to another session in a role gets a **role-qualified tag**, not
  `session:<id>`, so it doesn't pollute that session's history:
  `spawnedBy:<id>` when `spawnedBy` is a session, `forkedFrom:<id>` when
  `forkedFrom` is a point.
- An optional reference uses an **explicit `none`** case instead of a missing
  key or `null`: `"spawnedBy":"none"`, `"forkedFrom":"none"`. Values a runtime
  may not report use it too, as a value rather than a reference, such as
  `turn-ended`'s `runtimeCostUsd`. So does what was never recorded:
  `context-loaded`'s `unknown` lists, hashes and skill descriptions, for
  past sessions, and `turn-ended`'s `prompt` for past turns; and
  `context-loaded`'s `"skills":"none"` marks a load that isn't a skill
  catalog. `session-compacted` has either a `turnId`, when the runtime
  compacted itself in a turn, or a `fork`, when hark had a fork compacted. The Go zero value stays invalid, so "every field required, zero
  rejected" still holds.
- **Exception to "zero rejected": real zeros.** Values that may really be zero
  or empty (an exit code of 0, empty stdout, 0 tokens, a cost of 0, an empty
  error list) use parsed types with an unexported "set" flag, like `Spawner`'s
  `none`. The JSON holds the plain zero; the Go zero value stays invalid, so a
  forgotten field is still refused.
- Event types are past-tense Go types with hand-written names ending in `.v1`, such
  as `session-created.v1`. The suffix is fixed: it is never bumped.
- **Exception: client events.** `hark events append` records a client's own
  fact about a session as a `client:NAME` event: the type is the client's,
  with no `.v1`, and the server checks only that the payload is a JSON object
  of at most 64 KiB, never parsing it further. It is stored as
  `{"sessionId","payload"}`, tagged with the session. The `client:` prefix,
  which no built-in type has, keeps the two kinds from clashing now or later,
  and readers tell them apart by it. Client events are never in the registry,
  can't be subscribed to, and never reach an agent's conversation.
- Every field is a parsed type and required. Encoding uses `encoding/json/v2`.
  Unknown members and zero fields are rejected.
- No upcasting. The user's database is never deleted, and a migration on
  `main` is never edited. An event type on `main` changes in place,
  always, with no `.v2`: the same commit adds a migration that rewrites the
  stored events. That is not upcasting: nothing is rewritten at read time.
  Why: a rewriting migration plus the backup before it make versioned event
  types unnecessary, and the log holds one shape.
- Pending migrations run only after the server backs up the database next to
  it (`VACUUM INTO <db>.bak-<version>-<time>`). If the backup fails, the
  server exits and the database is untouched. Once the migrations
  succeed, the server removes older backups of that database, keeping the 3
  newest.
- Commands are vertical slices: **Parse → pure Decide(actor, command, facts) →
  Append** with the condition `{query, after: lastPosition}`. The append fails
  if a matching event was written after the facts were read.
- The actor is stored in event metadata.

### Account safety

- hark drives the unmodified `claude` CLI and never reads credentials.
- Nothing sits between Claude Code and Anthropic's API: no proxies, and no
  rewriting of Claude Code's requests.
- hark never sets `CLAUDE_CODE_ENTRYPOINT`, and removes one inherited from the
  server's environment, so Claude Code's own label applies. Don't change this.
- Claude Code runs the agent loop and hark runs the tool, as in OpenCode's
  claude-agent provider, so signing in and every request to Anthropic stay
  within Claude Code.
- Use is personal. Each user installs Claude Code and signs in to it
  themselves; hark never offers a login.
- Live tests run by hand, rarely. Never run them, or anything else that uses
  the user's Claude subscription, unless the user asks.

## Decisions

Choices whose reasons aren't visible in the code, kept so they aren't undone
by accident.

### Server and events

- Event sourcing uses a Dynamic Consistency Boundary: one log, where each
  append is conditional on what the command read. It runs on SQLite (WAL,
  pure-Go `modernc.org/sqlite`), with tags in an `event_tags` table. SQLite's
  single writer does what an advisory lock would, and an in-process broadcast
  tells readers of new events, so hark needs no database server.
- Plain HTTP on a Unix socket: file permissions are the access control, and
  a sandbox reaches the server if the socket is mounted.
- SSE ids are event positions, so a reconnect resumes exactly.
- TCP has no TLS: the network secures the wire, so listen on a private
  network's address, such as Tailscale's. hark never generates the server
  token, so it comes from wherever the user keeps secrets. Sessions keep using
  the socket, so their tokens never cross the network.
- The unit files in `doc/examples` belong to hark: they are the same on every
  machine and never edited, so an update can simply replace them. What differs
  between machines is a setting in `hark.toml`, which belongs to the user and
  survives updates. Each program reads and checks only its own table (the
  server's are all but `[compactor]` and `[titler]`), so a mistake in one
  doesn't stop the others. But each refuses a table that no program knows: a
  misspelt one would silently leave its program on the defaults. The units
  retry after a mistake too, never excluding exit status 2
  (`RestartPreventExitStatus=`), as a Go panic also exits 2 and a crash would
  then stop the program for good. The defaults are in the programs, never in a unit, and tests
  hold `doc/examples/hark.toml` to them.
- `install.sh` never starts or restarts anything: a restart cuts off running
  turns, and an agent in a hark session would cut off its own. It prints the
  commands instead, worked out from what systemd and the running server say,
  so a second run, also after a failure, still tells what is left. It records
  the hash of each unit it installs (`~/.local/share/hark/installed`), which
  tells an old unit of hark's, safe to replace, from one somebody edited, which
  it keeps as `.old`.
  It records each kept unit too, and tells of it until the file is deleted:
  nothing else shows whether its settings were moved to `hark.toml`. It never
  touches skills: tools made for that install them, and let people choose which.
- The user service's token is encrypted at rest as a systemd credential, never
  in a unit file or in `hark.toml`, which people copy and commit. The server,
  `hark-compactor` and `hark-titler` read the credential's file themselves, so
  their units need no shell and the token is in no process's environment. The
  units give the credential a blank default (`SetCredential=`, a lone newline,
  as systemd ignores an empty one), because systemd otherwise refuses to start
  a unit whose credential file is missing: the same unit then runs on a machine
  with no token, and a blank credential is no token. One that is there but
  can't be decrypted still stops the unit, as any does before systemd 258: older
  ones can't decrypt a user service's credential. Installing the service is the
  example unit's job, not a command's.
- `CREDENTIALS_DIRECTORY` is dropped from the server's environment at start, so
  that claude and the sessions' bash don't inherit it, and from that of the
  titler's command. This guards against accidents, not against a hostile agent:
  a session runs as the user, who can read the token anyway.
- Actors and spawners come from the session token, never from
  `HARK_SESSION_ID`, which is easy to set wrongly, while a token can't be
  guessed. This prevents mix-ups between sessions. It is not a security
  boundary: processes of the same user can read another session's token, and
  an agent that drops its own acts as the user.
- A message's images live in the same database as the events, in their own
  table, `images`, keyed by the sha256 of their bytes, and are written in the
  same transaction as the `message-received` event that refers to them. The
  event holds only each image's number (n in its `[image n]` tag), ID, media
  type and size. Why: histories are loaded by folding events, and `hark
  events`, `message read` and every client's stream carry them, so megabytes
  of base64 in an event would slow all of them; one transaction means an
  event never refers to an image that wasn't stored. The table is not a
  projection: it can't be rebuilt from the events, so it is kept like them.
  Clients fetch an image by ID, `GET /images/{id}`.
- Image tags are numbered per session, never per message, and the server
  refuses a number the session already used, so `[image n]` names one
  picture for the whole conversation; gaps from images deleted in a draft
  stay. Each image reaches the model after a sentence naming its tag. Why:
  Claude Code saves each image it is given and adds a note naming the file,
  numbered by its own counter (`…/images/1.png`, `2.png`, …), and hark can't
  remove those notes without rewriting Claude Code's requests. Tags that
  restarted at 1 with each message named two pictures alike, and next to
  those notes the model took them for a numbering that was off. Matching
  Claude Code's counter instead would follow its internals, which restart
  with a fresh runtime session.
- Clients shrink an image before sending it (`client.PrepareImage`, used by
  `message send --image` and `hark tui`): a long side over 1568 pixels is
  scaled down, which Claude would do anyway, and one still over 3.75 MB
  becomes a JPEG. The server refuses any image over 5 MB in base64. Why:
  Anthropic's API refuses such an image, and a refused image in Claude
  Code's transcript would likely fail the session's later turns too;
  shrinking on the client lets a big screenshot through, and stores what the
  model sees. The scaler is hark's own, since `client` uses only the
  standard library.

### Runtimes and the loop

- A `Runtime` interface with one real implementation, Claude Code, and
  JSON-serializable messages, so an external-plugin protocol stays
  mechanical. The interface keeps the door open; more providers aren't a goal
  now.
- The agent loop is a process manager reacting to events, and the queue is
  derived from events, so both survive crashes with no extra state.
- The scripted runtime is a real runtime, so tests are deterministic, free,
  and exercise everything except Claude.
- bash is served as an SDK-hosted MCP server on `claude`'s control channel:
  the pipe belongs to one process for one session, so it needs no token or
  listener. Fallback if that stops working: a stdio bridge in
  `--mcp-config` that forwards to the server with the session's token.
- hark's system prompt replaces Claude Code's default. Fallback if a login
  ever needs Claude Code's own: leave `systemPrompt` out and send hark's
  prompt as `appendSystemPrompt`.
- Claude Code's transcript is a cache, for the prompt cache and exact resume.
  The raw stream-json table is an archive: nothing reads it to make events,
  and a crash never rebuilds history from it.
- hark compacts a session by forking its Claude Code session and running
  `/compact` on the fork, launched exactly like the live one so that the
  fork reads its warm cache. The hark session is never forked or replaced:
  its ID, title and log stay, and only what the model receives changes. Why
  a fork: the session is never blocked, a failed compaction costs it
  nothing, and hark needs no summarizer of its own. The next turn to start
  after the fork is done resumes it, never one already running, so a turn's
  context doesn't change midway.
- What happened after the fork is told to it as text from hark's log, with
  the next message, after a note that it was compacted and how to search the
  log: a model that has only a summary may not know there is more to look up.
- A compaction asked for during a turn waits for its end, so
  `compaction-requested` and `compaction-started`, which says how far the fork
  covers the log, are two events. Forking in the middle would gain nothing, as
  the swap waits for the next turn anyway, and the whole running turn, which
  may be most of an agent's history, would be told again as text at full
  price. A request outlives a server restart, as nothing has been forked yet;
  a compaction that had started fails.
- A fork covers the log only up to the last turn the model answered in, or
  that completed. A turn interrupted while Claude Code starts never reached
  it, and hark can't tell that from one interrupted a moment later, so both
  are told to the fork: something may be told twice rather than lost.
- History told as text, to a fork or to a new Claude Code session in place of
  a lost one, is kept to 400 KB, about 100,000 tokens, or it could fill the
  context it was meant to free. The oldest commands and output go first, then
  replies before a turn's last one, as they can be looked up in the log; what
  was asked and what came of it stay.
- A fork's running cost starts from what its original's `claude` saved when
  it last exited, or from zero, so hark never takes a fork's total as its own
  cost: `session-compacted` holds what the compaction itself cost, and the
  fork's total then, which the next turn counts from. Claude Code gives no
  such figure for API time, so the first turn on a fork counts at most as
  long as it took.
- A runtime session is recorded as bound only once a prompt was written to
  it. A turn interrupted while Claude Code starts would otherwise drop the
  checkpoint or the catch-up that goes before the first prompt, with nothing
  to show that the model never got it.
- `turn-ended` says whether Claude is known to have received the turn's
  messages: it answered, or wrote a result. The turns since the last one it
  received are told to it again, all of them, before the next new messages,
  except those that a checkpoint or catch-up sent with them already tells.
  Interrupting a turn cancels its messages; a fault doesn't, so those still
  stand. hark can't always tell whether Claude got a prompt, and telling
  something twice is better than losing it.
- Claude Code adds content hark doesn't control or see: its billing header
  and an identity line before hark's prompt, a `<system-reminder>` with the
  account's email in a session's first user message
  (anthropics/claude-code#81138), and a `# Environment` message whose form
  changes between turns, so the cache past the system prompt and tools is
  reused only from turn 3. hark can't fix that without rewriting Claude
  Code's requests, which it won't do.

### Subagents and policies

- Subagents are message passing over the CLI: a child's news is an ordinary
  message, and there is no `hark wait`: a program that needs a reply follows
  `hark events --follow`.
- A spawner learning its child's fate is mechanism, not policy, so hark sends
  a session the events it subscribed to, each recorded in its own
  `subscribed` event: notices are an add-on to a session, not part of
  creating one. A child's spawner is subscribed to its turn ends when it is
  created, with no flag to opt out: a spawner that never heard its child
  finish was the problem. Any other list, or none, is `session subscribe` or
  `session unsubscribe` before the child's first message. Any session may
  subscribe to any other, not only to its children. A notice is
  a short JSON object each event type defines (`Notice`), such as
  `{"type","reason","errors","durationMs","tokens"}`: only what a parent acts
  on, since notices stay in its context until compaction. A turn's cost
  counts, as it helps the parent decide whether to reuse the child. `hark
  events` has the whole event. A child
  sends no report: its turn-end notice tells the spawner, who reads the
  child's last reply, so a child's turn costs its spawner one turn, not two. Only lifecycle events can be subscribed to;
  streamed ones would flood the spawner.
- A notice's message is labelled `notify`, and a client knows a notice by that
  label, never by its text alone: what a session sends carries no label, so
  one it writes in a notice's shape shows as written. Clients ignore fields
  they don't know, so a newer server's notice still reads as one. Only the
  server can send one: a request with a session's token gets no label, and any
  other request is from the user.
- A subscription that would close a loop of subscriptions is refused, decided
  from every recorded subscription with a conditional append, so two racing
  subscribes can't both pass: two sessions that hear each other's turn ends
  would start each other's turns forever. A child can't subscribe to the
  spawner that hears it.
- A title is data, like a cwd: hark stores and shows it and never requires
  or invents one. `--title` on `session new` is optional for everyone, and a
  session without one has `"title": null` and no `session-titled` event.
  `session-titled` is written with `session-created` when a title is given
  and again by each `hark session title`; the title is the latest of them,
  and the event's actor and client say who set it. Naming is policy: the
  coordinator skill tells spawners to pass `--title`, and an optional titler
  can watch the one event type and name what is left. The server once
  enforced a title and made up `Untitled session N`; both are gone, since a
  made-up name hid the difference between "named" and "not yet".
- Client events (`client:NAME`) keep the server small: a policy, such as a
  session recap, records its own facts about sessions without a built-in
  event type, command and field for each. The server stores them without
  interpreting them and has no schemas for them yet; a per-type check would
  go in the append's Decide, so the API wouldn't change.
- A notice's message ID is derived from the event's position and the
  subscriber, so after a crash the server finds which notices it already sent
  without storing anything else. Notices from before an event could have
  several subscribers used the position alone, and are still recognised.

### Bash, middleware and context

- hark runs bash itself, so the log records each call and its result.
- Text reaches commands through `env`. `{{VAR}}` interpolation was dropped
  as too complicated.
- Every middleware is one rack-like "around" wrapper. A config entry is an
  executable or an inline snippet, never a plain tool like `tee`, which would
  take the rest of the chain as arguments.
- The bash call's `description` is required, in the imperative, and
  non-blank is its only limit: each refusal costs the model a round trip.
- hark loads instruction files and skills itself, the same for every
  runtime; Claude Code runs with no setting sources. Skill bodies aren't
  preloaded: the agent loads one with `hark skill add NAME` when its
  description matches. There is no skill tool. The command, not `cat`, so
  each load is an event that clients can show. It searches the session's
  skills path when it runs, like a command on `PATH`: the skills a new
  session in the session's own cwd would be shown, found by the same code.
  A skill added or renamed since the session started loads by its new name,
  so disk wins over the catalog in the session's prompt, which can't change.
  The cwd is the session's, fixed for its life, not where its bash has
  cd'd, so the skills it sees don't move with it. `skill add` finds the skill's `SKILL.md`,
  then does what `hark context add` does, through the same code, so a skill
  is loaded like any file. It was `skill read`, which stays as
  a hidden alias only because running sessions' system prompts are frozen
  and name it.
- What a session loaded is recorded in `context-loaded`, one event per load:
  at creation its instruction files and skill catalog, then each
  `hark context add` or `skill add`, each file with its sha256. Its watched
  files are the union of these events, and its catalog, a record of what it
  was shown and told, the latest one that holds a catalog. It replaced
  `skills-cataloged`, so no two events record the same skill list.
- hark watches every session's loaded files, with no opt-out: like a
  spawner learning its child's fate, it is mechanism, not policy. A session
  acts on stale rules otherwise. A changed file is told as a short message from `system`
  that names its path and tells the agent to reload it with
  `hark context add` before acting on instructions from it, not the file's
  text: the full copy cost every session that loaded the file, and a notice is
  enough, since only a session that acts on the file needs it, and then it
  reloads. The notice counts as delivered, so a session that never reloads
  isn't told again each turn: only a further change tells it again. It
  travels with the session's next message, never starting a turn by
  itself, so hark reads the paths when a turn starts rather than watching
  them with inotify: only the text then matters, a rename over a path is an
  edit, changes made while the server was down are caught, and no watcher
  is needed. A session's own edits count too, since hark can't tell who
  changed a file. A hash that was never recorded counts as changed, so a
  past session gets a notice for each of its files once. The skill catalog is read
  again too, but its notice names a skill added or removed, or changed only
  when its description did: the catalog is all such a session saw, so a
  body edit is no news to it, and a description that was never recorded
  can't be compared. A file that is no
  longer UTF-8 text is told of as one that can't be shown, since it can't be
  reloaded either, and a path that is no longer a regular file reads as missing. Each
  such message is followed by an event that says what it told
  (`file-change-sent`, `catalog-change-sent`), so a client knows a notice
  from data, never by reading its text, and the agent's text stays as it was.
- Each bash call gets `HARK_TOOL_CALL_ID`, so a hark command it runs can
  record an event naming that call (`skill-added`), and a client can draw the
  event in place of the call without parsing the command.
- The base prompt is embedded in the binary, so it matches its version.
  hark has no skill for agents outside it: only its own sessions are taught
  the CLI.

### hark tui, hark worktree, hark schedule, hark-titler and hark-compactor

- `hark tui` decodes events leniently, by unversioned type name, so a
  slightly newer server doesn't break it. It is always the user: it ignores
  `HARK_SESSION_TOKEN`.
- It renders Markdown with goldmark and a renderer of its own, not Glamour
  (+1.2 MB instead of +19 MB, about 20× faster, and no fixed 256-colour
  styles), in the terminal's 16 colours only, so light and dark terminals
  need no detection. The exceptions are the message bands, the input's box and
  the status bar, whose roles hold fixed colours, mostly Gruvbox dark, until
  light/dark themes land. No chroma: +5.3
  MB, and its themes bring that problem back.
- Image thumbnails are Bubble Tea's own `View.Images`, which uses kitty's
  Unicode placeholders, so they scroll with the text and survive redraws, and
  falls back to other protocols or half-blocks elsewhere; the TUI places
  them and has no graphics code of its own. It fetches a message's images
  only as they come into view, and keeps the thumbnails, so a long history
  doesn't load every picture.
- `hark worktree` keeps ownership in git config
  (`branch.<name>.harkSession`) and never asks hark about a session. One
  owner per branch, unowned branches are denied, and nothing is ever handed
  over. Its help is its documentation.
- `hark schedule` is a separate binary on systemd user timers, not part of
  the server: the server stays scheduler-free, and a timer fires even when no session
  is open. If the server is down at that moment, the service, ordered after
  `hark.service`, retries for about 6 minutes, then stays and `list` shows it
  as overdue, so a failed run is never lost silently. Each schedule is a timer and a
  service holding the whole brief, so nothing else is stored and removing the
  two units removes it. It always starts a fresh session and never resumes
  one: a resumed session has a cold prompt cache after a long wait, so a
  fresh one costs no more and carries no stale context. The brief travels
  base64-encoded in one `Environment=` line, because systemd treats `$`, `%`,
  quotes and backslashes specially and escaping arbitrary text is error-prone.
- `hark-titler` is the naming policy, outside the server: an event
  subscriber on `client`, so core has no naming code. It works with any
  model because the model is a command the user gives (`--llm`), with no
  default and no provider in the code. It titles at a session's completed
  turns 1, 2, 4 and 8, then never again, so a title settles and its cost is
  bounded. It gives the model only the user's messages, cut short: cheaper
  than the replies, and they say what the session is for. It titles only a
  session with no title or one whose latest title is its own, told by the
  event's client label, so a title anyone chose is never lost. With no saved
  position it starts at the log's end, so past sessions aren't renamed in
  bulk.
- `hark-compactor` is the compaction policy, outside the server like
  `hark-titler`. It is the only thing that compacts sessions unasked: hark
  turns Claude Code's own auto-compaction off (`DISABLE_AUTO_COMPACT`), with
  no fallback to it, so that one mechanism decides, and a compaction never
  comes in the middle of a turn. The cost: while it isn't running, or during
  one very long turn, a context can fill up.
- It keeps no saved position, unlike `hark-titler`: what is due follows from
  the log and the clock alone, so a state file could only disagree with them.
  Every compaction costs a request, so in doubt it doesn't ask for one: not
  when the cache may have expired, not even for a very large session, as its
  next turn warms the cache and triggers it again; and not on the size of a
  turn that ran before or beside the last compaction. This limits only when it
  asks: a request made while a turn is running waits on the server for that
  turn's end, however late, and nothing checks the cache again.
- By default it compacts an idle session only if nothing spawned it: most
  subagents are never resumed, so compacting them would waste a request each.
  The size limits apply to them too, as long-working ones are what grows.
- It compacts at 350,000 tokens because a turn can't be compacted midway, and
  one turn can add over 450,000: that must still fit in a window of
  1,000,000. The limit of 50% of the window is for smaller windows: 100,000
  on one of 200,000.
- An idle session below 100,000 tokens isn't compacted: having the full
  context is worth more than what compacting saves. The size limits don't
  look at that minimum. The token limit is never below it, and where the
  percentage is, on a window under 200,000, a session held back by the
  minimum would fill up.
- Archiving a session does one thing. It never touches git; what happens to
  a session's worktrees is up to whoever archives it.

## Tests

Everything goes through the CLI, so most tests are "run commands, check
JSON". The hard part is the model: it is nondeterministic, slow and costs
money. So most tests don't touch it.

The default suite (`go test ./...`) never runs the real `claude` or touches
the network. It covers:

1. sessions on the scripted runtime (`session new --runtime scripted
   --script FILE`);
2. command logic, as pure unit tests;
3. end-to-end CLI tests with testscript, in `cmd/hark/testdata/script` and
   `cmd/hark-worktree/testdata/script`;
4. middleware tests;
5. the Claude Code adapter against a fake `claude` (`harktest/fakeclaude`);
6. the TUI, with teatest.

Opt-in: a local model (`go test -tags local`) and live Claude (`go test -tags
live`).

## Terms

- A **slice** is only a vertical slice: one package per command, which
  parses, decides and appends.
- A **feature** is a change to what hark does that a user or an agent can
  see.
