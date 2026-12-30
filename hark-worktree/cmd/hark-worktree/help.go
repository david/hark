package main

const topHelp = `hark worktree: git worktrees whose branches are owned by hark sessions.

Usage: hark worktree <command> [args]

hark worktree creates a worktree per piece of work and records which hark session
owns its branch, so a session edits only the branches it owns. It works in any
git project: the repository is the one containing the current directory. Who
owns a branch and what is landed, it asks git only. It uses the hark server for
two things: new and claim record each worktree on its owner, and archive removes
the worktrees of a session that is done and archives it. list and check never
need the server.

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

Events
  new and claim record a client:worktree-added event on the session that becomes
  the owner, {repository, path, branch}, and archive a client:worktree-removed for
  each branch it removes, with its last commit too: {repository, path, branch,
  commit}. repository is the main checkout, and path is "none" for a branch
  without a worktree. They tell archive where to look, and you what there was:
  hark events ID --type client:worktree-added,client:worktree-removed. Git has the
  last word on what exists and who owns it.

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
  archive <session>      remove the landed worktrees of a session and all it
                         spawned, and archive them; refused if work is unfinished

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
Outside a session no owner is recorded, and a note on stderr says so. With an
owner, a client:worktree-added event is recorded on it first, which needs the
hark server; outside a session none is needed.

Exit 0 on success. Exit 1, changing nothing, when: the name is not a valid
branch name; a branch or a path of that name already exists; the start branch
does not exist; the default branch can't be determined (set hark.baseBranch); the
event can't be recorded, as there is no server or no such session.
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
reassigns it, with --session outside a session. Prints "<branch> owned by
<session>". The owner gets a client:worktree-added event first, which needs the
hark server. If the session already owns the branch, only the event is recorded
again: that registers a worktree made before there were such events.

Exit 0 on success. Exit 1, changing nothing, when: the branch is the default
branch or doesn't exist; another session owns it, naming it; outside a session
and --session is missing; the event can't be recorded, as there is no server or
no such session.
`,
	"archive": `Usage: hark worktree archive <session>

Clean up after a session whose work is over: remove the worktrees and branches
that it and every session it spawned own, directly or not, then archive them all
as hark session archive does. If anything is unfinished, it reports all of it and
changes nothing. No session gets a turn.

Arguments
  session   the session's ID. A session may give its own, from its own turn, which
            then doesn't count as running. Its later commands fail if its
            directory was in a worktree that is gone. An archived session is
            fine: what is left of its worktrees is removed.

Where it looks: in the repositories and worktrees named by the sessions'
client:worktree-added events, and in the repositories that contain the sessions'
directories, archived sessions included. What no longer exists is skipped. The branches are those that git says
these sessions own. It never touches the main checkout, the default branch, or a
branch that another session or nobody owns.

Loose ends, each of which refuses the whole:
  - a session that is running or has messages waiting, unless it is archived or
    killed;
  - a worktree with uncommitted or untracked files. Ignored files don't count, and
    are deleted with it: all that is in an ignored folder, also a worktree of
    another repository;
  - a branch with commits that aren't on the default branch. A commit that was
    rebased or cherry-picked onto it counts as landed (git cherry), but a merge
    commit or a squashed branch doesn't. git cherry ignores whitespace, so a commit
    that differs from a landed one only in that counts as landed too;
  - any branch in a repository whose default branch is owned by a session, as that
    can't be the one that work lands on: set hark.baseBranch;
  - a worktree that is locked, has submodules or another worktree inside it, or no
    longer has its branch checked out, as in a rebase or with a detached HEAD;
  - a branch that is checked out in the main checkout or in several worktrees, or
    whose worktree git has forgotten while its folder is still there.

Prints one JSON object, also when it refuses or fails halfway:
  {"sessionId", "status", "archived": [ID...],
   "removed": [{"repository","path","branch","commit","owner"}...],
   "left": [the same, for what is found and not removed],
   "looseEnds": [{"repository","path","branch","owner","unfinished": [TEXT...]}...]}
status is the session's, and archived the sessions that this call archived. commit
is the branch's last one: git branch NAME COMMIT brings it back until git prunes
it. For a session that is busy, repository, path and branch are "none".

Exit 0 when the session is archived. Exit 1, with the reason on stderr, when:
  - there are loose ends: nothing was removed or archived;
  - something failed halfway, or the session became busy: removed and left say how
    far it got, and nothing was archived. Run it again once that is solved: it goes
    on from there;
  - there is no such session or no server, git fails, as for a repository that is
    there but can't be opened, the default branch of a
    repository can't be determined (set hark.baseBranch), or HARK_SERVER is a URL,
    as the worktrees may then be on another machine: nothing changed, and no JSON.
`,
}
