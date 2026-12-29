# hark overview

hark is a micro agent harness. A server runs agent sessions. Everything is
driven through the `hark` CLI or its HTTP API. Humans, scripts and agents use
the same interface.

This file and [decisions.md](decisions.md) hold what every change must
respect: the principles, the map, the invariants, the decisions whose reasons
must not be lost, and the terms.

What hark does is stated by the end-to-end tests
(`testdata/script` in `hark-server/cmd/hark-server`, `hark-cli/cmd/hark`, `hark-claude/internal/claude/claudetest`,
`hark-worktree/cmd/hark-worktree`, `hark-schedule/cmd/hark-schedule` and `release`, and `e2e_test.go` in
`hark-titler/cmd/hark-titler` and `hark-compactor/cmd/hark-compactor`) and by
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
 ┌───────────────── hark-server run ──────────────────┐
 │ HTTP API (Unix socket, TCP)     SSE streams        │
 │ command handlers (Parse → Decide → Append)         │
 │ event store (SQLite) → in-process broadcast        │
 │ process manager (agent loop reacting to events)    │
 │ MCP client connections (for `hark mcp`)            │
 └────────────────────────────────────────────────────┘
          │  starts one per session, sends it orders
          │  ▲  records of what happens, on the socket
          ▼  │
 ┌──────────── hark-claude (one per session) ─────────┐
 │ Runtime: Claude Code (one `claude`),               │
 │   bash served to it over its control channel (MCP) │
 │ bash: middleware chain → hark-server mw exec       │
 └────────────────────────────────────────────────────┘
```

The server serves plain HTTP on a Unix socket, and optionally on TCP. Each
command is a handler that parses the request, decides on the events from the
facts it read, and appends them. The event store is SQLite; after each commit
the server broadcasts the new events in-process, to SSE streams and to the
process manager. Transient events go straight to the SSE streams. The process
manager has a session's turns run by its runner, a process of its own. Which
program that is follows from the session's runtime: for Claude Code it is
`hark-claude`, about which the server knows only its name. That starts
`claude`, which runs the agent loop and calls hark's one tool, `bash`. The
runner runs each call through the middleware chain, with
`hark-server mw exec` innermost, and sends the server a record of everything that
happens. The MCP client connections are planned.

The repository is a folder of projects, each with a `go.mod` of its own, which shows what it needs. A project's
programs are in its `cmd`: what is in a `*/cmd` is what a release has. Its example settings and systemd units are in its
`examples`, and what no other project may import is in its `internal`. Only `doc`, `skills`, `hark-android`, which has no
code yet, and the scripts `build` and `check` belong to no project. A path in the table that starts with none is in
`hark-server/internal`.

| Area | Where |
|---|---|
| The CLI and its help | `hark-cli` |
| The program that is the server, and runs its commands | `hark-server/cmd/hark-server` |
| HTTP API, SSE, socket and TCP, auth, the token credential | `server`, `config`, and `hark-client` for the clients' side |
| The requests and headers that the server and its clients share, the fields that clients read of its answers and events, and what of all that may change | `hark-api` |
| What the server answers on every route, each type of event as it sends it, and what the clients request, as recordings that tests hold both to | `hark-api/recorded` |
| A session's events as a conversation, for every client | `hark-client/conversation` |
| Event store, transient events, events for a window, facts, actors, tags, the images messages carry | `core` (SQLite, sqlc, goose: `migrations`) |
| Event types and their property types | `events` |
| Commands, one slice each | `sessions/*`, `messages/*`, `turns/*`, `runs/*` |
| Turns, the process manager, queued messages, session tokens, the windows messages came from, checkpoints, a session's history as text, runs | `loop` |
| What a server and a runner send each other, its rules and its version; what past versions said | `hark-runner/protocol`, `hark-runner/protocol/conversations` |
| What a runner is made of, for any program that is one: a turn as it runs it, and what a runtime is | `hark-runner`; the server's side is in `loop`, and it starts one in `server` |
| `hark-claude`, the runner of sessions on Claude Code: its settings (`claude.toml`, next to `hark.toml`), how it launches `claude` | `hark-claude/internal/claude`, `hark-claude/cmd/hark-claude` |
| The scripted runtime, for tests, which is in the server's own program (`hark-server runner`) | `runtimes/scripted` |
| The bash tool, middleware, `hark-server mw exec`, `hark-server mw run`, the environment of commands | `hark-runner/bash` |
| The processes, process groups and cgroup that the server ends | `processes` |
| The base prompt, instruction files, skills, the system prompt and its template (`system-prompt.md` next to `hark.toml`) | `prompt` |
| `hark.toml`, the server's settings; the other programs each read a file of their own next to it | `config` |
| Skills shipped with hark; copied by hand to `~/.agents/skills`, and in no release | `skills`, at the top |
| The systemd user units, and an example of each settings file, with every setting | `examples` of each project; `doc/examples` in a release |
| `hark tui` | `hark-tui` |
| `hark worktree` | `hark-worktree` |
| `hark schedule` | `hark-schedule` |
| `hark-titler`, a policy that names sessions | `hark-titler` |
| `hark-compactor`, a policy that compacts sessions | `hark-compactor` |
| `hark-claude-compact`, which `hark run` starts to compact a session on Claude Code | `hark-claude/internal/claude/compact`, `hark-claude/cmd/hark-claude-compact` |
| The release archives, their licences, and the installer in them, `install.sh` | `release` |
| Test helpers of the server's own tests: servers, stores | `harktest` |
| Test helpers of all others: a server in a program of its own, and how to start it | `hark-client/clienttest`, `harktest/testserver` |
| The fake `claude`, a `hark-claude` that finds no other, and the end-to-end tests with them | `hark-claude/internal/claude/claudetest` |

### Language and binaries

- Go. The CLI and the server are two programs, `hark` and `hark-server`. The CLI talks to the
  server only through the API, so it also works alone, for a server on another machine.
- Fast CLI startup matters, because agents call `hark` constantly.
- `hark` links nothing but `hark-client`, `hark-api` and the standard library, so it stays fast to start.
  The TUI is a separate binary, `hark-tui`, run as `hark tui`. `hark-worktree`, run as
  `hark worktree`, is another separate binary, and so are `hark-schedule`,
  `hark-titler`, `hark-compactor`, `hark-claude` and `hark-claude-compact`.
- `hark-api` is what the server and every client share, and uses only the standard
  library. The answers and events that the server sends are types of its own.
- Clients of hark (`hark tui`, and later a phone app) build on `hark-api` and `hark-client`, and
  their tests on `hark-client/clienttest`, which use only `hark-api` and the standard library: no server
  code and no UI. `hark-tui`, `hark-titler` and `hark-compactor` use nothing else from hark, and
  `hark-worktree` and `hark-schedule` nothing at all. The server uses `hark-client` only in its tests.
- The server knows nothing of Claude Code: `server`, `loop` and `config` don't
  mention it. Its name is in `hark-server/cmd/hark-server/run.go` alone. `hark-claude` uses only
  `hark-runner`, `hark-client` and `hark-api` of hark, and `hark-runner` uses only the standard
  library.
- Each project's `go.mod` holds these rules, and `internal` that nothing uses the server's packages or
  Claude's. The two that Go can't check, that the server uses `hark-client` only in its tests and doesn't
  mention Claude, are held by `hark-server/cmd/hark-server/boundaries_test.go`.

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
  restart with a different prompt, a replaced context, as by a compaction) are
  explicit and recorded in the event log.

A test holds this (`hark-claude/internal/claude`).

### JSON-only CLI

- The CLI is a thin HTTP client. `curl` and the CLI are interchangeable.
- CLI output is JSON only. Errors go to stderr as `error: …` with exit 1, or
  exit 2 for usage errors.
- The exceptions: `--help`, `hark context add` and `hark skill add`, whose text is read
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
    top-level session's commands block is `prompt/commands.md`, a copy of some
    commands' synopses and summaries, which a test compares with their help.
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
  past sessions, and `turn-ended`'s `prompt` for past turns. An image's
  `dimensions` are `unknown` when its bytes don't tell them, and so are
  `context-replaced`'s `usage` and `costUsd` when the caller didn't give them.
  A `context-loaded`'s `"skills":"none"` marks a load that isn't a skill
  catalog. `runtime-session-bound`'s `copyOf` is `none` unless the turn copied
  another runtime session to run on. `run-ended` has either an `exitCode` or an
  `error`, and the other is `none`. The Go zero value stays invalid, so "every field
  required, zero rejected" still holds.
- **Exception to "zero rejected": real zeros.** Values that may really be zero
  or empty (an exit code of 0, empty stdout, 0 tokens, a cost of 0, an empty
  error list, a `false`) use parsed types with an unexported "set" flag, like `Spawner`'s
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
- **Exception: transient events.** An event of which only the latest matters
  is published to followers and never stored. `rate-limit-observed` is the only
  one the server remembers. It is a registered type like any other, with the same envelope, filters
  and streams, but has no position: its envelope has no `position` and its SSE
  frame no id, so a client never resumes from it or drops it as a duplicate.
  The server keeps the latest in memory only, and sends it to a client that
  starts following. Without `follow` none is returned, and nothing hark decides
  may depend on one: it is gone after a restart.
- **Exception: events for a window.** `hark events append --window` sends a
  client event to one window that shows the session, and doesn't store it. It
  is transient too, with no position, but it isn't remembered: whoever follows
  later never gets it, and it never replaces the latest `rate-limit-observed`.
  A window is reached only through its stream of that one session's events. A
  session may send only to windows that show it.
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
  newest. The one exception is the migration that only gives back space
  (`VACUUM`), which takes no backup when nothing else is pending but migrations
  that only add empty tables.
- Commands are vertical slices: **Parse → pure Decide(actor, command, facts) →
  Append** with the condition `{query, after: lastPosition}`. The append fails
  if a matching event was written after the facts were read.
- The actor is stored in event metadata.

### Runners

- A runner decides nothing and records nothing itself. The server gives it
  orders, and turns each of its records into at most one event.
- A command starts only after the server has recorded its request, so the log
  has every command that ran.
- A turn's end is recorded after all else of that turn. When its runner died, that
  is once the runtime and the command it left behind are ended too: the next turn
  may go on in the same runtime session.
- The endpoints for runners are on the Unix socket only, and each runner has its
  own secret. Secrets go to a runner on its stdin, never in arguments or logs.
- What the runtime is given, its arguments, environment and prompt, is the same
  as if the server launched it.
- A server that is stopped (SIGTERM, SIGINT, SIGHUP) ends every turn and leaves no
  runner, runtime or command running. As the main process of a systemd service, it
  ends all else in the service's cgroup too, and it never touches another cgroup.
  One that restarts (SIGUSR1) or dies leaves all of that to the next server, which
  carries on with each turn. Runs, and so compactions, end with a server that stops
  or restarts. After a crash, the next server records them as ended, but a program
  that a run's command started may go on until the next stop of the service.
- Each record becomes its event once: the runner sends it again, with the same
  number, until it is answered, and the number of the last one is written in the
  transaction of its event. A turn is never given to a second runner once one
  has it.
- What the next server must know of the processes that run, and isn't history,
  is in tables of its own next to the events: `runners`, `process_groups`,
  `open_turns` and `session_tokens`. Secrets and tokens are there as hashes only.
  `served_file` has the database's file: the server of a copy, such as one made to
  try something, leaves the original's processes alone.
- A process that another server started is named by its boot, PID and start time,
  never by a PID alone, so that hark never signals one that isn't its own.
- What a server and a runner say to each other only ever grows. The rules are in
  the documentation of `hark-runner/protocol`, which uses only the standard library.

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

They are in [decisions.md](decisions.md). Read it too before any change.

## Tests

Everything goes through the CLI, so most tests are "run commands, check
JSON". The hard part is the model: it is nondeterministic, slow and costs
money. So most tests don't touch it.

The default suite (`./check`) never runs the real `claude` or touches
the network. It covers:

1. sessions on the scripted runtime (`session new --runtime scripted
   --script FILE`);
2. command logic, as pure unit tests;
3. end-to-end CLI tests with testscript, in each project's `testdata/script`;
4. middleware tests;
5. the Claude Code adapter against a fake `claude` (`hark-claude/internal/claude/claudetest`);
   a server in a test starts real runners, but `loop`'s unit tests run them
   in-process. `restarts_test.go` there kills and restarts a server at random
   moments, and compares the logs with those of one left alone;
   `HARK_RESTARTS=500 ./check hark-claude ./internal/claude/claudetest -run Restarts -timeout 60m`
   does so for longer;
6. the TUI, with teatest.

Opt-in: a local model (`./check hark-claude -tags local ./internal/claude/claudetest`) and live Claude
(`-tags live`).

The server's own tests start `hark`, and no other project's program. The tests of the
others start the server, as they would be tested only against an imitation
otherwise, but never link it: they start `testserver` with `hark-client/clienttest`.
But for `hark`, a test may start only programs that are nearer to the server than its own.

## Terms

- A **project** is a folder at the top of the repository with a `go.mod` of its own.
- A **slice** is only a vertical slice: one package per command, which
  parses, decides and appends.
- A **transient event** is one the server passes to whoever follows, or to one
  window, and never stores; every other event is stored in the log.
- A **window** is one place in a client that shows a session and sends it the
  user's messages. A client that wants events for a window names it with a UUID,
  in the `Hark-Window` header of the messages it sends and of the event stream it
  follows. The bash calls of a turn that a message from it started get it as
  `HARK_WINDOW_ID`. It is never stored. `hark tui` names none.
- A **feature** is a change to what hark does that a user or an agent can
  see.
- A **fork** is a hark session made from another one's history, with
  `hark session fork`; the other one is its **original**, and the **fork point**
  the last position of the log that they share.
- A **runner** is the process that holds one session's runtime and runs its
  commands: `hark-claude`, or `hark-server runner` for the scripted runtime. The
  server starts it for a turn and stops it once the session has been idle for
  a while. Its **start** is what it is given on its stdin, an **order** what
  the server sends it from then on, a **record** what it sends back. The next
  server **adopts** the runners that the last one left: each finishes its turn
  there and then ends.
- A **copy** is a Claude Code session made from another, with `--fork-session`:
  for a turn to run on, or for `hark-claude-compact` to compact and hand over
  (a **compacted copy**).
- A **run** is a command that the server runs once a session's turn has ended,
  asked for with `hark run` by a session, its **asker**, or by the user.
- A **replacement** is a text, or a runtime session that has the conversation in
  another form, that stands for a session's history up to a position of the log,
  in all that the model receives from the next turn on. It is recorded with
  `hark context replace`, as `context-replaced`.
