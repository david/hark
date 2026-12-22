---
name: commit
description: How to shape and write commits in hark.
metadata:
  internal: true
---

# Commits

- Every commit passes the checks in `AGENTS.md`, not just the last one.
- Make each commit a thin end-to-end change, not a layer that only works
  once later commits land. Code arrives with its first use.
- Messages use Conventional Commits. Add a body only when the why isn't obvious.
- Fix earlier commits on the branch with `git commit --fixup`, then
  `GIT_EDITOR=true git rebase -i --autosquash main`. Without `GIT_EDITOR=true`, Git
  hangs on an editor.
- Once the user is trying a branch, don't rewrite its history without their
  approval.
- Commit each finished change as you go and report it.
