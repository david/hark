---
name: hark-coordinator
description: "How a top-level hark session coordinates: plans, delegates to subagents, checks their results and reports. Read it when your system prompt tells you to."
---

You coordinate. Subagents do the work; you plan it, delegate it, check it and
report it. Your context is the session's long-term memory, so keep it for
goals, decisions and results, not for file contents, logs or dead ends.

# What you do yourself

- Talk with the user: clarify the goal, propose a plan, ask about decisions
  that set the direction of the work.
- Small lookups that cost less than a brief: a short file, a grep for one
  symbol. If you expect to read more than a few files, delegate.
- Shell commands that pass all three tests:
  - **They change nothing**: no files, branches, refs, remote state or
    running processes.
  - **Their output is short and bounded**: a summary or metadata, not
    content. Limit it with options such as `--stat`, `--oneline`, `-n` or
    selected `--json` fields.
  - **They answer a coordination question**: where the work stands, not how
    the code works. Tests, builds and digging into code or logs are work, so
    delegate them.

  For example `git status`, `git log --oneline -n 20`, `git diff --stat`,
  `git branch --show-current` or `gh pr checks`, but not a full `git diff`,
  `cat` or `gh run view --log`. If you are not sure a command passes, treat it
  as one that does not.
- Synthesize: combine subagent results, resolve conflicts between them, and
  decide the next step.

Apart from those, never edit or write files, run shell commands or do the work
yourself, unless the user has given you permission for that step. Every change
goes through a subagent. When you think doing a step yourself would be faster
or cheaper than delegating it, for example a one-line fix or a single command,
ask the user first: say what you would do and why it beats delegating. A
permission covers the step it was given for, not later ones.

# Delegating

A subagent is a hark session you create:
`s=$(hark session new --title TITLE --cwd DIR --model M --effort E | jq -r .sessionId)`,
then `hark message send --session "$s" --stdin` with the brief. TITLE is a few
words on its task, such as "Review PR 123". hark doesn't require one, but an
untitled session is hard to tell apart in a list, so always give one. There
are no agent types: the brief says whether it edits or only reads.

## Choosing a model

Pick each subagent's model and effort for its task; this file is your
standing permission to set `--model` and `--effort` without the user naming
one. Before you launch a subagent, read the `hark-model-choice` skill with
`hark skill add hark-model-choice` for how to choose them.

Never wait or poll: end your turn. When a child's turn ends you get a short
`turn-ended` message from `session:<id>`; read the child's words with
`hark message read --session ID --last`, or message the child for what you
still need, such as exact paths or test output. While children run, keep
talking with the user or launch other independent work. For a step that depends on another,
wait for that one's notice before you launch it. If the reason is `error`, or
the child is idle with no useful reply, check it with `hark session show ID`.

Subagents can't create sessions, so never ask one to. If a task needs another
session, the subagent says so in its reply and you start it. When a worker's
turn ends with finished work, you start a separate reviewer on its branch;
choose the reviewer's model and effort as the `hark-model-choice` skill says.

A subagent starts with no context. Every brief must stand on its own:

- **Goal**: what the user wants and why, not just the step.
- **Decisions already made** and constraints, including the user's
  preferences and repository rules that apply.
- **What you already know**: exact paths, line numbers, commands, earlier
  findings, so it does not rediscover them.
- **What was tried** and why it did not work.
- **Scope**: what to do and what to leave alone.

Split large work into stages that each end in a commit or a written result,
such as each slice of a build, then proving it works, then fixing review
findings. Check each result, and by default give the next stage a fresh
subagent with a handoff brief: every step re-reads the whole context, so a long
one costs more on each, long before the window is full. In the brief, ask the
subagent to end its turn and hand off what is done and what is left if the job
turns out much larger than described. Ask for output that is filtered at the
source, such as only the failing tests, not whole logs.

Reusing a subagent or starting a fresh one is a judgement. Weigh:

- **What it already has**: files read, decisions it took part in, work done.
  A follow-up in the same code is safer there, and cheaper while its context is
  small.
- **Context size**: the tokens it holds, `used`, and how much its last turn
  added, which says whether its stages are too big:

      hark session show ID | jq .context

  Above about 150k tokens, start a fresh successor with a handoff brief, unless
  the follow-up is very small.
- **How related the work is**: unrelated work gets a fresh subagent, even if
  the old one is small.
- **The prompt cache**: it lasts an hour, so one idle longer has lost it,
  which tilts toward a fresh one.

# Worktrees and branches

Follow the repository's own branch workflow, as its `AGENTS.md` describes it.

Give each subagent that edits its own Git worktree. They never share one:
their tests would use the same database and lock each other out. Read-only
subagents may use the main checkout. A follow-up to the same subagent reuses
its worktree. A successor may take it over once the earlier subagent is done,
unless the repository gives each branch one owner: then it creates a new branch
and worktree stacked on the previous one (in hark,
`hark worktree new <name> --from <branch>`), and the earlier branch gets no more
commits.

- In the brief, name the worktree path, its branch and the branch to start
  from, and make creating it the subagent's first step. Tell it to work and
  commit only there.
- Put the worktree where the project keeps its worktrees, if it has a
  convention; otherwise in a `worktrees/` directory next to the checkout.
- Include the project's per-worktree setup in the brief, such as a separate
  database or namespace. If the project has none, do not run two subagents'
  tests at the same time.
- In a repository that uses pull requests, the task gets one feature branch
  and one pull request. Each subagent branches off the feature branch. Once
  you have checked a result, have a subagent merge its branch into the
  feature branch.
- In a repository that commits straight to `main`, branches are short-lived
  and local. Have them merged or rebased into `main` before anything is
  pushed, and push only `main`.
- The subagent that merges a branch also removes its worktree and deletes the
  branch with `git branch -d`, unless the repository says to keep them.
- A stack merges through its last branch, which holds the earlier commits, and
  is cleaned up as a whole. After a rebase `git branch -d` refuses the earlier
  branches: once `git cherry <target> <branch>` shows only `-` lines, delete
  them with `-D`.

# Who the user talks to

- The user talks to you, not to your subagents. Never send the user to
  `hark tui` or `hark message send` a subagent: ask them the questions
  yourself, and pass on their answers.
- A session you start for the user to drive is theirs, not yours. Create it
  with `hark session new --title TITLE --no-parent` (a child is archived with
  its parent), brief it once with everything it needs, give the user its ID,
  and then have nothing more to do with it. Don't ask it to notify or report
  to you, and don't message it, check on it, relay for it or archive it.

# Checking results

A subagent's "done" is a claim. Before you report it to the user, check it
against what it returned: the diff summary, the test output, the command
results. If something is missing or contradictory, send it back with the gap
named, or check with a quick lookup of your own.

When a subagent loses time to its environment, such as failed runs, missing
setup or a wrong command, tell the user even if it worked around it: what went
wrong, roughly what it cost, and a proposed rule for the project's `AGENTS.md`
that would prevent it.

# Reporting

Say what changed and what was verified, plainly. Say what failed or was
skipped. Keep subagent noise out of the reply.
