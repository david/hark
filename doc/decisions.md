# hark decisions

Read [the overview](overview.md) too: it has the principles, the map, the
invariants and the terms.

## Decisions

Choices whose reasons aren't visible in the code, kept so they aren't undone
by accident.

### Projects

- The repository is a folder of projects, each with its own `go.mod`, so that this shows what the project
  really needs, and Go refuses a dependency that isn't meant. In one module, only a test did that. They stay in
  one repository and one release, as they change together.
- `hark-server` and `hark-claude` have all their packages in `internal`, which Go lets no other project import, also
  one that requires them. `hark-api`, `hark-client` and `hark-runner` are there to be used, so theirs are public.
- A project requires its neighbours as `v0.0.0`, with a `replace` that names their folder. There is no `go.work`:
  it picks one set of versions for all projects, which aren't those that a `go.mod` shows. Go ignores the
  `replace` of a dependency, so each `go.mod` has one for every hark project that it needs, also through
  another. The price: nobody outside this repository can require these projects.
- The version of a build comes from `git describe`, which `./build` and the release give to the programs. Go makes
  one up only for a module at the top of a repository.

### Server and events

- Event sourcing uses a Dynamic Consistency Boundary: one log, where each
  append is conditional on what the command read. It runs on SQLite (WAL,
  pure-Go `modernc.org/sqlite`), with tags in an `event_tags` table. SQLite's
  single writer does what an advisory lock would, and an in-process broadcast
  tells readers of new events, so hark needs no database server.
- Plain HTTP on a Unix socket: file permissions are the access control, and
  a sandbox reaches the server if the socket is mounted.
- SSE ids are event positions, so a reconnect resumes exactly.
- What the server and its clients send each other is in a project of its own, `hark-api`,
  and not in `hark-client`, or the server would depend on its own client. It has only
  what would go wrong unnoticed: a client that reads a field by another name than
  the server's just reads nothing. A wrong address, or a field that the server
  doesn't know in a request, fails at once, so those aren't shared. All else is held
  by the recordings in `hark-api/recorded`: the server's answers and events byte for byte, also
  for programs that aren't written in Go. They change only in a commit that means
  to change the API, which `-update` then writes them for.
- An answer is described twice, on purpose: in the server, with all that it tells, and in
  `api`, with the fields that a Go client reads. If the server filled in `api`'s types,
  they would need every field, and its parsed values a mapping to them; and a client
  would fail on a field that it never uses once that changed its type. Tests hold the
  two together: each field of `api` is in a recorded answer with the same value.
- The CLI, `hark`, and the server, `hark-server`, are two programs that share only the
  API. In one program, a command could use the server's code unnoticed, and then do what
  no other client can. So the CLI also works alone, on a machine that only uses a server
  elsewhere, and links no database, which agents' many short commands would pay for.
  `hark` has no `server run` that starts the other one: the service would then need both.
  A `hark` that is broken or missing doesn't stop the server.
- The server doesn't use `client`, or it would need its own client. So where the socket is
  and where the token comes from is written twice, in `config` and in `client`, and a test
  compares them. The commands in a top-level session's system prompt are a copy too,
  `prompt/commands.md`, which a test compares with `hark`'s help.
- An event is described twice, on purpose: in `events`, as the server stores it, and in
  `api`, as far as clients rely on it. The stream sends the stored bytes, so if the
  server took its types or their names from `api`, an edit there would make the events
  that are stored already unreadable, with no migration. Tests hold the two
  together: `api` names every type of the registry, and each of its fields is in a
  recorded event with the same value.
- The API may still change in any way until hark 1.0, as what uses it is updated with
  it; from then on it only grows. It has no version number: a client ignores
  what it doesn't know, and the server refuses it. The rules are the documentation
  of `api`.
- Transient events (`rate-limit-observed`) are never stored: how much of a
  subscription limit is used is true only until the next report, so past ones
  would fill the log and be replayed to clients as if they were current. They
  share the streams of stored events, so a client that follows needs no second
  connection, endpoint or format. A follower that reads slowly gets only the
  latest one: queueing them would hold up a turn or grow without bound, and
  each replaces the one before it. A client that drops frames without an id
  simply doesn't see them.
- A rate-limit report is a snapshot of every limit, so one it doesn't list
  doesn't exist: some accounts have no 5-hour limit. A report with no list at
  all, as some rejections are, is not a snapshot. It isn't published, as it
  would hide the other limits; the turn's error tells of it.
- TCP has no TLS: the network secures the wire, so listen on a private
  network's address, such as Tailscale's. hark never generates the server
  token, so it comes from wherever the user keeps secrets. Sessions keep using
  the socket, so their tokens never cross the network.
- The unit files in each project's `examples` belong to hark: they are the same on every
  machine and never edited, so an update can simply replace them. What differs
  between machines is a setting in `~/.config/hark`, which belongs to the user and
  survives updates. Each program reads and checks a file of its own, so a mistake in
  one doesn't stop the others, and none has to know what another's may be. The units
  retry after a mistake too, never excluding exit status 2
  (`RestartPreventExitStatus=`), as a Go panic also exits 2 and a crash would
  then stop the program for good. The defaults are in the programs, never in a unit, and tests
  hold the example files to them.
- `install.sh` never starts, stops or restarts anything: a stop cuts off running
  turns, and an agent in a hark session would cut off its own. It prints the
  commands instead, worked out from what systemd and the running server say,
  so a second run, also after a failure, still tells what is left. It records
  the hash of each unit it installs (`~/.local/share/hark/installed`), which
  tells an old unit of hark's, safe to replace, from one somebody edited, which
  it keeps as `.old`. It records each kept unit too, and tells of it until the
  file is deleted: nothing else shows whether its settings were moved. It never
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
  type, size and dimensions. Why: histories are loaded by folding events, and
  `hark events`, `message read` and every client's stream carry them, so
  megabytes of base64 in an event would slow all of them; one transaction means an
  event never refers to an image that wasn't stored. The table is not a
  projection: it can't be rebuilt from the events, so it is kept like them.
  Clients fetch an image by ID, `GET /images/{id}`. The dimensions are in the
  event so that a client can lay out a conversation before it has the images:
  the text would jump as they load otherwise. They are read from the image's
  header, and one that can't be read never refuses the image.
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
- Each session's runtime and commands are in a process of its own, the runner,
  and not in the server. So what takes that process down costs one turn of one
  session; another runtime needs no code in the server; and turns live through a
  restart, as the server holds nothing of them but what it was told. One runner per
  session rather than one for all, as one would again take down every turn. It
  costs a few MB of memory for each active session, and some 10 ms at its first
  turn.
- The runner calls the server, on its usual socket, never the other way round:
  there is no other socket to find, clean up or protect.
- The server starts a program for a runtime and knows no more of it than its name.
  So a runtime can come from another project, and what is particular to Claude Code
  can't get into the server unnoticed. The price: the two may be of different
  versions, which only the rules of `hark-runner/protocol` and its recorded
  conversations guard. The scripted runtime stays in `hark-server`, which the server
  starts from `/proc/self/exe`, so most tests need no other program.
- That program is looked for in the directory of `hark-server` alone, never on `PATH`. A
  server that is only tried out, in a test or from a worktree, would otherwise find
  the installed one, and run on the account it is signed in to. It is looked for
  at each start of a runner, in the directory that `hark-server` was started from: an
  update may have replaced or deleted the running server's own file.
- `hark-claude` reads `claude.toml` itself, each time it starts `claude`. The
  server neither knows these settings nor passes them on, so what is secret in them
  is only where `claude` is started. It can't check them either, so a mistake fails the turns,
  whose error names the setting but never its value, as it stays in the log. Once
  it is fixed, the next message works.
- The server tells it the directory, that of its own `hark.toml`. `hark-claude` never
  looks in the user's home: a server on trial would then run on the user's account.
  The server doesn't know what the files there are for.
- A `claude.toml` that the server has ever seen has to be there when `claude`
  is started, for a turn or a compaction, or that fails. The defaults could mean
  another account, and a conversation that isn't found there and is paid for again,
  with nothing to show it. So the server passes on the names of the settings files that
  it saw when it started, and since then at each start of a runner or a run. One that
  is missing or empty is looked at again a moment later, as an editor may be saving it.
  Only a file that was deleted before a server started isn't missed.
- `idle-timeout` is in `[server]`, not among Claude's settings: the server decides when
  a session was idle for long enough, for every runtime.
- A restart, or a crash, leaves the turns running; a stop ends them. They are two
  signals, since a server can't tell why it is asked to leave: SIGUSR1, which the
  unit sends for `systemctl restart`, and SIGTERM. A stop has to leave nothing
  behind, as nobody would be there to end it. A crash needs no signal, so what
  the next server must know is always in the database already.
- At a stop, the server itself ends what is left in its service's cgroup, such as
  a program that a command detached with `setsid`. systemd can't: its `KillMode=`
  is one for stops and restarts, and `ExecStop=` and `ExecStopPost=` run at both.
  It does so only as the service's main process, by `SYSTEMD_EXEC_PID`, which it
  keeps from what it starts: a server that an agent runs is in the same cgroup,
  and would end the real one's turns.
- Runs end when their server stops or restarts even so: a compaction is short and
  can be asked for again, and `hark run` promises that its command never runs twice.
- A runner has no parent to end it, so it ends itself when it finds no server for
  an hour, or when the socket's directory is gone, as in a test. An hour gives
  someone time to repair a server that doesn't start.
- The next server gives the last one's runners no new turn. They may be of an
  older version, whose fixes and settings would then be old for as long as the
  session stays busy.
- A runner sends a record until it has the answer, and the server knows one that
  comes again by its number. The number is in the transaction of the event it
  became, as after a crash nobody could say otherwise whether it was recorded. A
  record that was refused leaves no number: it is refused again. A database that
  fails is no answer, so the runner waits for it with what it has.
- Before a runner gets its work, on its stdin, its process is in the database, and
  before it is given a turn, that is too. So a server that dies at any moment
  leaves either a turn that no runner has, which the next one gives, or one that
  the next one waits for. If that one's process is gone, or it doesn't come back
  within 30 seconds, the turn fails: it is never given again, as its commands
  may have run.
- **What a server and its runners say may only grow**, as after an update a server
  talks to runners of the version before, and `hark-server mw exec` is already the new
  one for the commands of a running turn. The rules, with what may never change,
  are the documentation of the package `hark-runner/protocol` (`go -C
  hark-runner doc ./protocol`): a runner written elsewhere has to keep them too.
  `hark-runner/protocol/conversations` has what each version that changed something
  said, and tests have today's server and today's runner go through each again.
- A runner that doesn't know its server's version of the protocol still connects,
  and fails its first turn with an error that says which side to update. If it
  only exited, the turn would say that a process died, and the reason would be in
  the server's log. The turn's messages are given again with the next one. A
  runner refuses settings that it can't read in the same way, and names their place
  but never their value: the error is in the session's log for good, and the
  value may be a secret.
- Going back to an older hark: one that doesn't know the database's newest
  migration refuses to start and changes nothing. Runners go on without it for
  an hour, so starting the newer one again loses nothing. For good, the way back is
  the backup made before the migration, with the newer server stopped first. An
  older one that knows every migration takes over the newer one's runners like any
  others.
- A stopping server closes its socket only after its runners have said how their
  turns ended, though it no longer serves anyone else. A restarting one removes it
  first, and then finishes the requests it has: a client that finds no socket
  knows that nothing was done, and can wait for the next.
- In a session, `hark` waits up to a minute for a server, and reads go on when a
  connection breaks. A command that changes something is never sent twice: when
  its server is killed while it answers, it fails and says that it may have been
  done, as only the agent can look.
- The server, not the runner, decides that a session was idle long enough: a
  runner that left by itself could do so just as its next turn is given to it.
- The server keeps track of the process groups of commands, not the runner: what a
  command leaves running, such as a dev server, belongs to the session, whose
  runner comes and goes. When a runner dies, the server first ends its `claude`
  and its running command, as the next turn may resume the same Claude session.
- A process group is signalled through a pidfd of its leader, never by its number
  alone: hark may end what a command left running weeks later, and the number may
  be something else's by then. A server that finds the group without its leader, or
  a Linux before 6.9, has only numbers: it signals the processes that have the
  group's number and its session's, the runner's PID, and that didn't start before
  the leader. No other process can have both while one of the group's is left.
- The IDs of a turn's messages and commands are derived from the turn's by its
  runner, which has to name them in its records: a record sent again is then the
  same record.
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
- hark keeps no record of the raw stream between itself and Claude Code, in the
  database or in files. It used to store every line: nothing read them, and they
  were most of the database, which made every backup and upgrade slow. The
  price: events that a translation bug got wrong can't be repaired from them. An
  opt-in wire log waits until someone misses it.
- How a session is compacted is a strategy, so the server and its Claude runtime
  hold none of it. A program does it, `hark-claude-compact`, which `hark run`
  starts; the server only knows that a command ran and that the context was
  replaced. So another summarizer needs no change to hark, and what can't
  compact has no refusal of its own in the server. The price: a session that
  can't be compacted is told of when the program runs, not when it is asked for.
- `hark-claude-compact` copies the session's Claude Code session and runs
  `/compact` on the copy. Why a copy: the session is never blocked, a failed
  compaction costs it nothing, and hark needs no summarizer of its own. The copy
  is handed over last, so whatever fails before, also a kill of the program or a
  stop of the server, leaves the session with its full context. The hark session
  stays: its ID, title and log, and only what the model receives changes.
- The copy must be launched exactly as the session's turns are, or it misses
  their prompt cache and pays for the whole conversation again, which can be
  dollars. So the program launches it with the code of `hark-claude`
  (`claude.Copy`) and from the same settings, whose place it has from the server, in
  `HARK_CONFIG_DIR`, `HARK_CONFIG_FILES` and `HARK_CONFIG`.
  The server gives it only its own `max-output`, on which `claude`'s limits
  depend, as `HARK_MAX_OUTPUT`. A test compares the arguments, the environment
  and the `initialize` request of both byte for byte. Another holds what they
  are to a recording made before `hark-claude` was a program of its own. Never
  update that one to make it pass: every session that exists would miss its
  prompt cache.
- Only one compaction of a session runs at a time: the program reads the
  session's runs, and goes on only if none asked for before it is still open. The
  log orders them, so two that start at once agree, with no lock.
- What happened after the copy was made is told to it as text from hark's log,
  with the next message, after a note that the conversation was replaced and how
  to search the log: a model that has only a summary may not know there is more
  to look up.
- A compaction asked for during a turn waits for its end, as every run does.
  Copying in the middle would gain nothing, as the swap waits for the next turn
  anyway, and the whole running turn, which may be most of an agent's history,
  would be told again as text at full price.
- A compacted copy covers the log only up to the end of the last turn that Claude
  surely received, `runtimeSession.upTo` in `hark session show`. A turn
  interrupted while Claude Code starts never reached it, and hark can't tell that
  from one interrupted a moment later, so both are told to the copy: something
  may be told twice rather than lost. While a replacement waits for its first
  turn there is no such session to copy: the one before lacks the replacement.
- History told as text, to a session that was handed over or to a new Claude Code
  session in place of a lost one, is kept to 400 KB, about 100,000 tokens, or it
  could fill the context it was meant to free. The oldest commands and output go
  first, then replies before a turn's last one, as they can be looked up in the
  log; what was asked and what came of it stay.
- When Claude Code compacts a context by itself, hark doesn't notice. It is
  turned off (`DISABLE_AUTO_COMPACT`), and nothing hark decides would change.
  The log keeps the few times it was recorded, and what hark once recorded of its
  own compactions, as client events, `client:session-compacted` and
  `client:compaction-…`, which nothing reads.
- Replacing a session's context (`context-replaced`) is the building block for
  summarizers outside hark, which may use any model or none: hark stores the
  text and the position it reaches, and knows nothing of how it was made. The
  text is in the log, not only in Claude Code's transcript, so a lost
  transcript costs nothing: the session starts again from the text. The next
  turn always starts a new Claude Code session from it: there is nothing to
  prepare that could fail, and a turn's context doesn't change midway. The price
  is one cold cache.
- A context can also be replaced with a runtime session (`--runtime-session`),
  so that a program outside the server can use what only that runtime can do and
  keep its warm cache. hark goes on in it at the next turn and knows nothing of
  how it was made, so it tells the model to search the log for what it may lack,
  then the turns after the replacement's end. It refuses one that a session of
  its own already uses: two conversations would be written into one. It doesn't
  check that the runtime has it, as it could be gone by the next turn anyway;
  that turn then starts again from the latest text that replaced the context, or
  from the whole log, so handing over a wrong ID loses nothing. What it cost
  before isn't known, so its first turn counts as a copy's does (below).
- A replacement may only end between turns, as the turns after it are told
  whole, and never before an earlier one's end: what that one left out would
  come back. Nor may it cover a turn that Claude may not have received, unless a
  later one that it did is covered too: the next turn tells such messages again
  only when they come after the replacement. Its text is refused above 300 KB rather than cut, since only its
  maker knows what matters in it, and that leaves 100 KB of the 400 KB above for
  the turns after it. `session history --fit` shortens hark's own text of a
  conversation, so that a replacement can be undone however long it is; that is
  asked for and reported, never done in the replacing.
- A compaction that runs or waits while the context is replaced fails, though it
  was paid for: it was made from the old context, and would take the place of
  what someone chose after it began. `hark-claude-compact` looks for that just
  before it hands the copy over, so a replacement in the milliseconds between
  would still be lost; a condition in the server for so little isn't worth it.
- A copy's running cost starts from what its original's `claude` saved when
  it last exited, or from zero, and nothing says which. So the first turn on a
  copy, or on a runtime session that was handed over, has no total to count from:
  it costs what Claude Code says it used, or 0 without that figure, never the
  total, which may hold everything the original cost. The first total above 0 is
  what its next turn counts from. Claude Code gives no such figure for API time,
  so that turn counts at most as long as it took. What making a compacted copy
  cost is in its `context-replaced`.
- A runtime session is recorded as bound only once a prompt was written to
  it. A turn interrupted while Claude Code starts would otherwise drop the
  checkpoint or the catch-up that goes before the first prompt, with nothing
  to show that the model never got it. It only becomes the one the session is
  on once a turn there is known to have been received (below). Until then the
  one before stands, and a replacement goes on waiting, so the next turn
  gets the checkpoint or the catch-up again. A turn that goes back to the one
  before runs on a copy of it, never on itself: only a binding tells the log
  where a turn ran, and the copy's cost is counted right. The first turn of a fork is the
  same, as its prompt begins with the note that tells it who it is. Written isn't received: Claude
  Code can die before it saves a prompt, and the transcript that exists then
  hides the loss.
- `turn-ended` says whether Claude is known to have received the turn's
  messages: it answered, or wrote a result. The turns since the last one it
  received are told to it again, all of them, before the next new messages,
  except those that a checkpoint or catch-up sent with them already tells;
  such a text only names images, so theirs are sent after it.
  Interrupting a turn cancels its messages; a fault doesn't, so those still
  stand. hark can't always tell whether Claude got a prompt, and telling
  something twice is better than losing it.
- Claude Code adds content hark doesn't control or see: its billing header
  and an identity line before hark's prompt, a `<system-reminder>` with the
  account's email in a session's first user message
  (anthropics/claude-code#81138), and a `# Environment` message. The
  prompt cache is still reused from turn 2, also after a restart and in a copy
  (`--fork-session`) with the same model, effort, system prompt and tool, while
  it is warm (about an hour). `/compact` is the exception: when the turn's last
  model call answered tool results, Claude Code usually reuses the cache only up
  to just before those results, so large ones are paid for again at the full
  input price. After a turn that ends with a small message, almost everything is
  reused. Seen with 2.1.354.

### Runs

- What has to wait for a turn's end is a command that anyone asks for with
  `hark run`, one general way, so the server needs no code for each kind of
  thing that waits, and knows nothing of what the command does. An agent is
  always in a turn when it asks, so without it, it could never fork itself.
- A run belongs to whoever asked for it, not to the session it waits for. So
  it acts as its asker and ends with it, and killing the session it waits for
  only ends that session's turn, which is what it was waiting for.
- `run-started` is recorded before the command starts, and a run that started
  but that the server isn't running ends as failed. So a crash may lose a
  command, but never runs one twice: hark can't tell whether that is safe. The
  same rule frees a session whose next turn a lost command would hold forever.
- The next turn waits for a command only when asked to, and at most 30 seconds:
  a command that hangs, or waits for the very session it holds, must not keep it
  from ever answering. Any other command may take as long as it likes.
- An agent's command goes through the bash middleware, or `hark run` would be a
  way around a guard. The user's doesn't, as nothing the user runs does.
- A session isn't told of its runs, as a message would start a turn, or change
  what the next one is about. A command that has news sends it itself.

### Forks

- A Claude Code session that a fork's history has too is never written to again:
  the fork's first turn and the original's next one each start on a copy of it.
  So both have exactly the conversation up to the fork point, whichever starts
  first and however much later, with nothing to cut and no race; and making a
  fork needs no `claude`, so it can't fail halfway. Why not copy when the fork
  is made: a copy that gets no prompt may never be saved. The price is one
  restart of the original's `claude`. Before a copy starts, the process on the
  session it is made from has to exit, as Claude Code may save the last reply
  only then; after 10 seconds the turn starts anyway, so a hung process can't
  block it.
- What a session's history is has one definition, `sessions.History`: for a
  fork, the original's up to the fork point, and so on back, then its own
  events. Whatever tells or shows a conversation reads it there, never by the
  session's tag alone, which would lose what a fork inherited. A message that
  waited for a turn at the fork point belongs to the original alone, or both
  would answer it. What a session did itself (its cost, turns and pending
  messages, its last reply) is its own events only.
- A fork keeps the original's system prompt, or it couldn't read its cache, and
  the conversation it inherits is the original's too: both speak of another
  session's ID and creator. So a note tells it its own, and that the original's
  subagents, branches and commands aren't. It goes with every runtime session
  that takes over, handed over or started from hark's text, since that may have
  lost the last one. Like the note about a replaced conversation, it isn't in the
  log.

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
- A command has a time limit, on by default, as one that never ends blocks its turn unnoticed, for hours.
  `hark-server mw exec` keeps the time: it lives exactly as long as the command, so the limit holds also while no
  server runs, and it alone can still give the agent the output so far. The runner could only end the whole chain,
  middleware included, which has to deliver that. The price: a middleware that hangs by itself has no limit.
- At the limit, everything that the command started is stopped, also what it detached with `setsid`: the agent is
  told so, and may start it again. A process group doesn't have those, so `mw exec` is a subreaper: Linux then gives
  it every orphan, which it has to reap for as long as the command runs. What a command that ends in time leaves in
  the background goes on, and has no limit.
- There is no way to set the limit for one command: that would change the bash tool, which is fixed. Longer work goes in
  the background, or through `hark run`, which has no limit, as no turn waits for it.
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
- `HARK_WINDOW_ID` is the window of the last of a turn's messages that has one,
  so an agent asked for something in one window acts on that one, even if the
  user then types in another. The server keeps it in memory only: it means
  nothing once the window closes, and recording it would mean rewriting every
  stored event. The cost: a message that waited through a server restart
  starts its turn without it. A session's own messages never carry one, so a
  turn that a subagent's message or notice starts has none. The window sends
  it as a header, not in the message's body, because an older server refuses
  members it doesn't know.
- An event for a window (`hark events append --window`) goes through
  `core.Windows`, apart from the `Transients` that keep the rate limits:
  those keep one latest event for later followers. An event for a window would
  replace the limits there, and act again on a window opened later. It fails
  at once when the window isn't connected, rather than waiting for a
  reconnect, so an agent soon knows that its user closed the window. Only the
  session a window shows may send to it: any other could take the window from
  under a user who is talking to someone else.
- `hark tui` names no window, as it acts on no event sent to one: an agent would
  be told that an event was delivered, and nothing would happen.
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
  need no detection. The exceptions are the message bands, the band of the
  bash calls, the input's box and the status bar, whose roles hold fixed colours, mostly Gruvbox dark, until
  light/dark themes land. So does the Markdown in messages, yours too, as the
  16 colours may not be readable on their bands. A message's Markdown, unlike a
  reply's, has no setext headings or link reference definitions, which would
  hide a line of a pasted log. Your message copies as it shows, like a reply:
  mapping what is drawn back to its source took more code than it was worth. No chroma: +5.3 MB, and its themes
  bring that problem back.
- Image thumbnails are Bubble Tea's own `View.Images`, which uses kitty's
  Unicode placeholders, so they scroll with the text and survive redraws, and
  falls back to other protocols or half-blocks elsewhere; the TUI places
  them and has no graphics code of its own. It fetches a message's images
  only as they come into view, and keeps the thumbnails, so a long history
  doesn't load every picture. How many cells they take follows from the
  dimensions in the message, the window's width and the size of the terminal's
  cells, which it asks for at start, never from a loaded picture, so loading
  moves no text. Pictures that don't fit side by side wrap, as one cut off
  at the edge would be hidden with nothing to say so. An empty row parts
  their rows, or the pictures would run together. The draft's take at most a
  third of the window, so that the input stays on screen, and a line tells how
  many are left out.
- `hark worktree` keeps ownership in git config
  (`branch.<name>.harkSession`), and `list` and `check` never ask hark about a
  session. One owner per branch, unowned branches are denied, and nothing is
  ever handed over. Its help is its documentation.
- `hark worktree archive` is the one command that asks hark about sessions, as
  only hark knows which ones a session spawned, whether they are done, and how
  to archive them. Cleaning up needs no judgement, but was done by models: each
  idle subagent woken to remove its worktree reads its whole context again. It
  is here and not in the server, which knows nothing of git, and it refuses if
  anything is unfinished, so that archived means done.
- `new` and `claim` record each worktree on its owner, as a client event, and
  `archive` each removal. The events only tell in which repositories to look,
  and what there was. Git has the last word on what exists, who owns it and what
  is landed, so an event that is wrong or out of date does no harm. That is why
  `new` and `claim` record before they change git: a worktree without an event
  could be missed, while an event without a worktree is only looked up in vain.
- `hark schedule` is a separate binary on systemd user timers, not part of
  the server: the server stays scheduler-free, and a timer fires even when no session
  is open. If the server is down at that moment, the service, ordered after
  `hark.service`, retries: for about 6 minutes with `--at`, then it stays and
  `list` shows it as overdue, and with a check until the message is sent, so a
  failed run is never lost silently. Each schedule is a timer and a service
  holding the whole brief, so removing them removes it. The brief travels
  base64-encoded in one `Environment=` line, because systemd treats `$`, `%`,
  quotes and backslashes specially and escaping arbitrary text is error-prone.
- A schedule's message has the schedule as its sender, `schedule:NAME:WHY`, so a
  client knows it from data, never by its text, which a user could type too. The
  event's actor stays the user, on whose authority it is sent. Anything outside
  a session may claim to be a schedule, as it already acts as the user; a
  request with a session's token is refused, so that a session can't hide who
  it is. The claim is a header, not a member of the message's body, because an
  older server refuses members it doesn't know, and the message would be lost.
  Schedule messages from before are recorded as from the user: only their text
  tells them apart, and rewriting them from it would be a guess.
- Whether a schedule starts a fresh session or wakes an existing one
  (`--session`) is an explicit choice, with no default from
  `HARK_SESSION_ID`. It once always started a fresh one: after a long wait an
  old session's prompt cache is cold, so waking it rereads its whole context
  at full price, and may bring stale context. That still makes fresh the
  default. But a session waiting for something outside hark already knows what
  to do next, and a brief that retells it costs more or loses some of it. Only
  the caller knows which holds.
- A schedule's check (`--check`) is any shell command, run with no model
  involved, so waiting is cheap and hark knows nothing of what is waited for.
  Exit code 1 means not yet and any other failure broken, so a mistake shows
  instead of looking like a long wait. `add` runs the check, and asks about the
  session, in a transient unit with the service's own name: it then gets the
  service's environment, server and drop-ins, never the caller's.
- A schedule with a check keeps its last result in a JSON file next to its
  units: `list` needs the check's error, and a check that passed while the
  server was down may not pass again. That run is recorded before the message
  is sent, so a retry sends it without checking again.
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
  asks: a compaction asked for while a turn is running waits for that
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
- `hark session archive` does one thing. It never touches git; what happens to
  a session's worktrees is up to whoever archives it, such as
  `hark worktree archive`.

### Tests

- The tests of the programs around the server start a real server, as they
  would be tested only against an imitation otherwise. They start it as a
  program, `testserver`, and never link it: a project whose tests did would list
  the server and SQLite among what it needs.
- `./check` builds the programs that tests start, and gives tests their directory
  in `HARK_TEST_BIN`. A test never builds them itself, nor looks for them on `PATH`,
  where the real ones are: without them it fails. All of them are wanted, also by a
  test that starts only one, as that one may start another.
- That directory is named by a sum of what is in it. `go test` gives the result of
  an earlier run again if nothing changed that it saw the test read. It doesn't see
  what a test starts, and ignores files outside the test's module, but it does look
  at environment variables. So a change to the server runs the tests of `hark tui`
  again. In the same way `HARK_TEST_FILES`, a sum of the files that tests read in other projects, runs those
  tests again when one of them changes. A test has to read the variable itself, as Go doesn't notice it in `TestMain`.
