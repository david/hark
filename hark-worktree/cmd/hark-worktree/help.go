package main

const topHelp = `hark worktree: git worktrees whose branches are owned by hark sessions.

Usage: hark worktree <command> [args]

hark worktree creates a worktree per piece of work and records which hark session
owns its branch, so a session edits only the branches it owns. It works in any
git project: the repository is the one containing the current directory. It
shells out to git only: it never asks hark about a session.

Ownership
  The owner is stored in git config as branch.<name>.harkSession, set to a
  session id. A branch has one owner, and only the owner edits it: a session
  S (env HARK_SESSION_ID) may edit branch B only when B's owner is S. Its
  parent, its children and every other session are refused. A session that
  needs to edit creates its own worktree with new, stacked on another branch
  with --from if needed. A session claims only a branch with no owner; only
  the user reassigns an owned one. Outside a session (no HARK_SESSION_ID,
  the user's own shell) hark worktree check allows everything, and claim
  --session sets any owner.

Worktrees directory
  new puts worktrees in <dir>/<name>. <dir> is, in order: the --dir flag on
  new; git config hark.worktreesDir (a relative value is relative to the main
  checkout); else the "worktrees" directory next to the main checkout, so
  <project>/main gets <project>/worktrees. The main checkout is the worktree
  that holds the .git directory. list shows every worktree git knows,
  wherever it lives.

Default branch
  The default branch is the one landed work goes onto. It is, in order: git
  config hark.baseBranch; the branch refs/remotes/origin/HEAD points at, if set;
  the branch checked out in the main checkout; else commands that need it
  fail and ask you to set hark.baseBranch. new branches from it (or from
  --from), list counts commits ahead of it, and check and claim refuse it.

Commands
  new <name>            create a worktree and a branch, and own it
  list [--json]          show every worktree with its owner
  check [branch]         exit 0 if this session may edit the branch
  claim [branch]         own a branch that has no owner

Run hark worktree <command> --help for a command's arguments, flags, exit codes and
refusals.
`

var cmdHelp = map[string]string{
	"new": `Usage: hark worktree new [--dir DIR] [--from BRANCH] <name>

Create a worktree on a new branch and record the calling session as its
owner. Prints the worktree's path.

Arguments
  name       the branch and worktree name, validated as a branch name; it must
             not contain "/" or "@".

Flags
  --dir DIR      worktrees directory for this call. Beats git config
                 hark.worktreesDir, which beats <main checkout>/../worktrees. A
                 relative DIR is relative to the main checkout.
  --from BRANCH  branch (or commit) to start from, instead of the default
                 branch (git config hark.baseBranch, origin/HEAD, or the main
                 checkout's branch).

Ownership: with HARK_SESSION_ID set, branch.<name>.harkSession is set to it.
Outside a session no owner is recorded, and a note on stderr says so.

Exit 0 on success. Exit 1, changing nothing, when: the name is not a valid
branch name; a branch or a path of that name already exists; the start branch
does not exist; the default branch can't be determined (set hark.baseBranch).
`,
	"list": `Usage: hark worktree list [--json]

List every worktree git knows for this project, wherever it lives: path,
branch, owner (a session id, or "-"), and the number of commits the branch
is ahead of the default branch. A detached worktree shows (detached).

Flags
  --json   print a JSON array of {path, branch, owner, ahead}
           instead of a table.

Exit 0 on success, 1 outside a git repository.
`,
	"check": `Usage: hark worktree check [branch]

Decide whether the calling session may edit a branch. Designed for scripts
and hooks: it prints nothing on success, and the reason on stderr on refusal.

Arguments
  branch   the branch to check; default is the current worktree's branch.
           In a detached HEAD during a rebase, the branch being rebased
           (from rebase-merge/head-name or rebase-apply/head-name) is used.

Exit 0 when allowed:
  - HARK_SESSION_ID is unset (the user's own shell), or
  - the branch's owner is the session.

Exit 1, with the reason on stderr, when:
  - the branch is the default branch (landed only by fast-forward from the
    main checkout), or the default branch can't be determined;
  - the branch has no recorded owner (suggests hark worktree claim);
  - the owner is another session, its parent and children included (names
    the owner);
  - HEAD is detached and no rebase is in progress.
`,
	"claim": `Usage: hark worktree claim [--session ID] [branch]

Record an owner for a branch.

Arguments
  branch   the branch; default is the current worktree's branch (or the one
           being rebased).

Flags
  --session ID   the session to record. Only for use outside a session (the
                 user's escape hatch): it sets the owner whatever it was.

Inside a session (HARK_SESSION_ID set) the session becomes the owner only when
the branch has no owner; --session is ignored. A branch owned by another
session is never taken over, whatever that session's state: only the user
reassigns it, with --session outside a session. If the session already owns
the branch, claim changes nothing and succeeds. Prints "<branch> owned by
<session>".

Exit 0 on success. Exit 1 when: the branch is the default branch or doesn't
exist; another session owns it, naming it; outside a session and --session is
missing.
`,
}
