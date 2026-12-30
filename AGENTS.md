# Agent guidelines

Before any change, read `doc/overview.md` (the principles, the map, the
invariants and the terms) and `doc/decisions.md` (the decisions whose reasons
must not be lost). Load each with its own command: one command printing both
would be cut in the middle. What hark does is stated by the testscripts and
`--help`.

- This repository is public. Code, commits, issues and test recordings hold no
  secrets (signing keys too), private host names or addresses, user names, email
  addresses, real home paths (write `/home/you`), names of private projects, or
  quotes from conversations. State the reason for a change, not who said it or
  where. Read a new recording in full before committing it.
- Planned work is in the issues of github.com/david/hark (`gh issue`). Whether
  work gets one is the maintainer's call, never a rule.
- An issue holds the goal, the Given / When / Then checks, what's known and
  the open questions. When work builds an issue, write the approved plan into
  it, and update it if the build differs.
- The commit that finishes an issue says `Fixes #N`; pushing `main` closes
  it. An item of an issue's task list is ticked when it lands. An item that
  needs its own plan becomes its own issue, linked from the list.
- A decision whose *why* must survive goes in `doc/decisions.md`,
  or in a short *why* comment in the code. The rest goes in commit messages.
- `doc/overview.md` changes only when an invariant, the map or a term changes,
  and `doc/decisions.md` only when such a decision does.
- `INSTALL.md` is what an agent follows to install or update hark, so a change
  that alters it updates it in the same commit: a binary, service, setting,
  file location, requirement, or a step someone must take when updating.

Skills (load one with `hark skill add NAME`):

- Commits: `commit`
- Events, their properties and tags: `event-modeling`
- Reviewing a finished branch: `code-review`

## Layout

hark is a folder of projects, each with a `go.mod` of its own (`hark-android`
has none yet), and no Go files at the top. It is split so that each `go.mod`
shows what its project really needs: a dependency you didn't expect is a design
problem to fix, not a line to add. Only `hark-api`, `hark-client` and
`hark-runner` hold code for other projects to import. Beyond that, projects talk
over the HTTP API or the runner protocol, and clients such as the CLI never use
the server's code.

- `hark-api`: what the server and its clients share
- `hark-client`: what clients are built on
- `hark-cli`: the `hark` command
- `hark-server`: the server
- `hark-runner`: what a session's runner is made of, and the runner protocol
- `hark-claude`: runs sessions on Claude Code
- `hark-tui`, `hark-titler`, `hark-compactor`, `hark-schedule`,
  `hark-worktree`: the programs around the server
- `hark-android`: an Android app, not built yet
- `release`: the release archives and the installer
- `doc`, `skills`: belong to no project
- `.agents`, `.github`: skills for work on this repository, and its workflows

The detailed map is in `doc/overview.md`.

## Terms

**Slice** and **feature** are defined in `doc/overview.md`, Terms.

## Rules

- The agent inside hark has exactly one tool, `bash`. Never add other tools,
  such as read, write or edit. A helper, if one is ever needed, is an executable on PATH.
- Prompt cache: a session's system prompt and the `bash` schema never change
  during its life. Changing data goes in env vars or messages. Notices are new
  messages, never rewrites of earlier ones. Cache-busting changes are explicit
  events. See `doc/overview.md`, Prompt cache.
- Report only what's worth acting on. For each finding, question or option,
  ask: if it's left alone, does it cause harm that's hard to undo or hard to
  notice? Leave it out if it's covered elsewhere, cheap to fix when it bites,
  or would change no decision. Don't list what you left out. When unsure
  about one, give it one line and say why.
- Until 1.0, hark supports updating from the version now installed, also while turns
  are running, and nothing older. Prefer simple code over compatibility with older
  versions or protection against rare cases.
- No comments. The rare exception is a short *why* when it isn't obvious.
- Before building something the user asked for, write Given / When / Then
  checks in plain words and show them with the plan.

## Commands

    ./check              # in every project: vet, gofmt, build, go.mod, and every test with -race
    ./check hark-tui     # the same in that project alone
    ./check hark-tui ./... -run QuotingTwice    # go test -race with these arguments alone, in that project
    ./build DIR          # every program, into DIR
    go generate -C hark-server ./...      # sqlc; commit the output, then git status is clean
    ./check hark-server ./cmd/hark-server -run 'TestScript/<name>' [-update]

- Run Go in a project's directory, or with `go -C PROJECT`.
- `go test` gives an earlier result again when only a file of another project changed. A test that
  reads one has to look at `HARK_TEST_FILES`, and `./check` has to include that file in it.
- The `go.mod` files name the same version of what several of them need, or `./check` fails. To update:
  `go get X@V && go mod tidy` in each project that `grep -l X */go.mod` lists. A project that
  needs another one of hark requires it as `v0.0.0`, with a `replace` for it and for each that it needs.
- Tests of the programs around the server start programs, which `./check` builds
  first. A plain `go test` doesn't, so those tests fail and say so.
- Worktrees and branch ownership: `hark worktree --help` (`hark worktree new`,
  `hark worktree check`). It is built from `hark-worktree`.
- Create worktrees with `hark worktree new` and remove them with `hark worktree archive`, never with plain
  `git worktree add` or `remove`.
- sqlc runs only through `go generate` (`go run …/sqlc@v1.31.1`). Don't install it
  or add it as a `tool`.
- Never delete the user's database. Test and private worktree databases are
  throwaway. A migration that's on `main` is never edited: a schema or data
  change is a new migration. An event type changes in
  place, never with a new version, and the same change adds a migration that
  rewrites the stored events.
- To try hark by hand, run a server private to your worktree:
  `hark-server run --config /dev/null --socket .hark/s.sock --db .hark/hark.db`,
  with `HARK_SERVER=$PWD/.hark/s.sock`. `--config /dev/null` keeps it off the
  user's `hark.toml`, whose `listen` address their own server uses, and off their `claude.toml`. Keep its socket in the worktree's
  `.hark/`, never in a scratchpad, whose paths are too long for a socket.
- Start a private server in the background and save its PID in
  `.hark/server.pid`. Stop it with `kill $(cat .hark/server.pid)`, never by
  matching its name (`pgrep`, `pkill`, `ps | grep`): other worktrees run
  servers too.
- Never start a server on a copy of the user's database with the real
  `~/.claude`: it resumes their sessions' interrupted turns through real
  Claude and writes into their transcripts. Test a migration on a fresh
  database, or with `CLAUDE_CONFIG_DIR` set to an empty directory.
- Build all the programs with `./build .hark`, never into the
  worktree's root: a server runs its sessions with the `hark-claude` next to its
  `hark-server`, not with the installed one.
- Run `git status` before each commit: `git commit -a` skips new files.

## Releases

Only the maintainer decides when to release, and pushes the tag. Never create or
push one unasked.

1. `go run -C release .` builds the archives and `SHA256SUMS` in `dist/`, as the
   workflow does: it fails if a module that is compiled in has no licence. To try
   the workflow itself, run it by hand on `main`
   (`gh workflow run release.yml --ref main`): it only keeps the archives as an
   artifact.
2. The tag is the version: `git tag vX.Y.Z && git push origin vX.Y.Z` on a pushed
   commit of `main`; the workflow refuses any other. It runs CI's checks, builds,
   and creates the release. A tag with a `-`, such as `v1.2.0-rc.1`, makes a prerelease, which
   the "latest" download leaves out.
3. `https://github.com/david/hark/releases/latest/download/hark-linux-amd64.tar.gz`
   (and `arm64`, and `SHA256SUMS`) then serves it. INSTALL.md relies on these
   names, and on the archive's top directory having the same name.

`release/install.sh` is run on people's machines: try a change to it in a
container, never with your own `HOME`. Its tests are testscripts in
`release/testdata/script`.

## Tests

Other workers run tests at the same time:

- Never use the default socket or database. Each test gets its own under its temp dir.
- Keep socket paths under 100 bytes.
- Tests that run git clear its environment variables (`GIT_DIR` and the like)
  first, so they can't act on the repository they run in.
- The default suite never runs the real `claude` or touches the network.
- Never put a proxy in front of Anthropic's API or rewrite Claude Code's
  requests. Never run live tests, or anything else that uses the user's Claude
  subscription, unless the user asks.
- End-to-end tests are testscripts in `hark-server/cmd/hark-server/testdata/script`, those of the CLI alone in
  `hark-cli/cmd/hark/testdata/script`, and those that
  need Claude Code, or the fake one, in `hark-claude/internal/claude/claudetest/testdata/script`.
- Stop a hung test by its PID, never with `pkill -f`: the pattern can match
  your own shell.
- In teatest, wait with `WaitFor` and a timeout. Never call `WaitFinished` with `WithFinalTimeout`: it fails the test from another goroutine, and the test hangs.
