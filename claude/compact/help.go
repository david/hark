package compact

const help = `hark claude-compact: compact a session on Claude Code, with its /compact; hark session compact runs it.

Usage: hark session compact ID
       hark run --session ID --after turn-ended -- hark-claude-compact ID

The hark server starts this program once no turn of session ID is running. Both
lines above ask for that; it does nothing when started in any other way. It

  1. copies the session's Claude Code session, which "runtimeSession" in hark
     session show names, and leaves the original as it is
  2. runs Claude Code's own /compact on the copy, which is launched as the
     session's turns are, so that it reads their prompt cache while that is warm
  3. hands the copy over with hark context replace --runtime-session, up to the
     end of the last turn that the session's model surely received

The session isn't blocked meanwhile. A turn that starts before the copy is
handed over has the whole history; the next one after it goes on in the copy,
and is told how to search the full history, and the turns since as text. If
anything fails, nothing is handed over and the session keeps its full context.

It prints {"sessionId","runtimeSessionId","upTo","usage","costUsd","position"}:
the copy, the log position it covers up to, what compacting used and cost, and
the position of the context-replaced event. hark records that output in the
run's run-ended event. When it fails it exits 1, with the reason on stderr:

  - a compaction of the session that was asked for earlier hasn't ended
  - the session is on another runtime than claude-code, killed or archived
  - the model has answered no turn since the session was created, or since its
    context was last compacted or replaced
  - its context was replaced during the compaction: that replacement stays
  - Claude Code refuses, exits, or takes over 15 minutes

It takes its settings from claude.toml, as hark-claude --help describes it, and
reads them when it runs. Every command that hark run starts is told where the
server's settings are and its max-output: hark run --help has the variables. It
has to be installed next to hark-server, or on the server's PATH, in the same
version.
`
