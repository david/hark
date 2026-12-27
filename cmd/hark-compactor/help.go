package main

const help = `hark compactor: compact sessions before their prompt cache expires or their context fills up.

Usage: hark-compactor [--idle DUR] [--deadline DUR] [--min-tokens N] [--children]
                      [--max-tokens N] [--max-percent P] [--config FILE]

A long-running event subscriber, meant to run as a systemd user service (see
doc/examples/hark-compactor.service). hark turns off Claude Code's own
auto-compaction, so while this isn't running nothing compacts a session but
hark session compact. It follows every session's events and has the server run
hark-claude-compact as hark session compact does, which never blocks the
session, when:

  idle  the session has used its prompt cache last --idle ago, no turn is
        running. The cache lives for 1 hour, and the next message after that
        pays full price for the whole history. Only sessions with no spawner,
        unless --children is given: most subagents are never resumed.
  size  a turn has ended with the context at --max-tokens or more, or at
        --max-percent or more of the model's context window, whichever is
        reached first. A turn can't be compacted midway, so this leaves room
        for a long one. Any session, subagents included, also when its next
        turn has started: the compaction then waits for that turn's end.

Settings are the flags below, or the same names without the dashes in
compactor.toml, such as idle = "55m" or min-tokens = 100000; a flag wins over
the file. It is read at start: restart to apply a change. A mistake in it is
refused, and so are settings that are left in a [compactor] table of hark.toml,
where they once were. doc/examples/compactor.toml has every setting. It also
takes

  server = "http://100.x.y.z:7070"   the server, when HARK_SERVER isn't set

With the defaults, a session is compacted for its size at 350,000 tokens on a
window of 1,000,000, at 100,000 on one of 200,000 and at 50,000 on one of
100,000.

  --idle DUR        default 55m.
  --deadline DUR    default 57m. From this long after the last use of the cache
                    on, hark-compactor doesn't ask for a compaction, for either
                    reason: it could read the whole history at full price. It
                    limits only when it asks: a request made while a turn is
                    running waits for that turn's end, however late that is.
                    More than --idle and at most 1h; keep it a few minutes
                    under that.
  --min-tokens N    default 100000. An idle session with a smaller context is
                    not compacted: having the full context is worth more than
                    what compacting saves. 0 for no minimum. The size limits
                    don't look at it: on a window so small that --max-percent
                    is reached below it, the session is compacted then, or it
                    would fill up.
  --children        compact idle sessions that another session spawned too.
                    Off by default.
  --max-tokens N    default 350000. At least --min-tokens, or 0 to turn this
                    limit off.
  --max-percent P   default 50, from 1 to 100, or 0 to turn this limit off.
                    With both limits off, only idle sessions are compacted.
  --config FILE     the file to read instead of
                    $XDG_CONFIG_HOME/hark/compactor.toml, else
                    ~/.config/hark/compactor.toml.

The last use of the cache is taken to be the end of the model's last answer
(assistant-message-completed) in the last turn it answered in, not the turn's
end, as a command may run long after it. A turn that is running a command isn't
idle, however long it takes. The context's size is that turn's contextTokens.

A session is compacted at most once until another turn ends, whether the
compaction worked, failed or was refused. A turn that was already running when
a compaction finished doesn't count, since it kept the old context. A
compaction anyone else asked for counts like its own, and so does a context
replaced with hark context replace. Killed and archived
sessions, and runtimes other than claude-code, are skipped.

It keeps no state: at each start it reads the log again and compares its times
with the clock, so after a restart, or a suspended machine, sessions are still
compacted on time, none twice, and one whose deadline has passed is left alone.
A first run therefore doesn't touch old sessions either. With a server on
another machine, the two clocks must agree.

It uses HARK_SERVER and HARK_SERVER_TOKEN like hark, with the client label
hark-compactor, and ignores HARK_SESSION_TOKEN. Without HARK_SERVER_TOKEN, the
token is the systemd credential hark-server-token. Each compaction it asks for
prints a line {"sessionId","reason","contextTokens","runId","position"}, where
reason is idle or size, runId is that of the command hark run starts to compact
it, hark-claude-compact, and position that of its run-requested event; its
run-ended event tells how it ended (hark session compact --help). Logs,
a refusal by the server included, go to stderr. It exits on SIGINT or SIGTERM,
and with status 1 when the server can't be reached at start; later it
reconnects by itself. Usage errors, and mistakes in the file, exit 2.
`
