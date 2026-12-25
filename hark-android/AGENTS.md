# Agent guidelines

Read `README.md` for the plan. hark itself is a separate project, checked out in
`../../hark/main`.

- Never edit in `main/`: work in your own worktree on a short-lived local
  branch, made with `hark worktree new <name>`. Edit only branches your session
  owns.
- Land on `main` only when the user says so, with a rebase and a fast-forward
  merge. There is no remote yet.
- Never edit hark from here. If the app needs a change in hark, tell the user.
- Never commit a server token, a private address, a signing key or a real home
  path.
