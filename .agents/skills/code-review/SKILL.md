---
name: code-review
description: How a finished hark branch gets reviewed before it lands on main.
metadata:
  internal: true
---

# Code review

- The session that coordinates the work, not the worker that built it, starts a
  separate reviewer worker to read the branch. A worker that can't create
  sessions says in its reply that the branch is ready for review. Choose the
  reviewer's model and effort by how complex the change is.
- Its brief holds only the user's request, the branch, and three questions:
  does the change do what was asked and nothing more? Is it correct for how hark
  is used today? Does it follow `AGENTS.md` and the skills? And one more: if
  the work has an issue, does the branch build what it asks, does the commit
  that finishes it say `Fixes #N`, and where the build differs from the plan,
  was the issue updated? And if the branch adds or changes a command or its
  help, does the help follow the rule in `doc/overview.md`, JSON-only CLI? It
  reads the code and the issue (`gh issue view`),
  and doesn't run hark.
- Report only findings that pass the rule in `AGENTS.md`, most important
  first, each with what goes wrong if it's left alone.
- Never fix findings automatically. The user decides.
- Then the coordinating session starts a tester, a fresh session that didn't
  build the branch, to prove it works. It works from the approved checks, tries
  the branch as a user would, against a server private to the worktree
  (`AGENTS.md`, Commands), and edits nothing.
