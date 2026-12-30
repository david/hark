# Installing hark

For an agent asked to install or update hark, or a person. hark runs Claude
Code sessions on a **server** machine, as systemd user services. A **client**
machine only talks to a server elsewhere. Run everything as hark's user.

## Rules

- **Never use sudo for hark.** Missing system packages are the user's to install.
- **Only the user logs in to Claude Code** (`claude auth login`).
- **Never print the server token**, or put it in a file in plain text. The user
  provides it, or approves your making one.
- **Always ask before stopping `hark`**, even if nothing seems to
  run: it cuts off every running turn, and none is resumed. Show what is running,
  subagents included:
  `~/.local/bin/hark session list --children | jq '.[] | select(.status=="running") | {sessionId,title}'`.
  From inside a hark session (`HARK_SESSION_ID` is set), don't: ask the user to.
- **Restarting it** leaves the running turns alone, and ends only compactions and
  commands of `hark run`. Ask before that too.
- Starting it when it isn't running needs no question.

## 1. Find out

```sh
uname -sm
echo "session: ${HARK_SESSION_ID:-none}, server: ${HARK_SERVER:-unset}"
ls -d ~/.local/bin/hark* ~/.config/systemd/user/hark* 2>/dev/null
grep -ho 'HARK_SERVER=[^ ;]*' ~/.bashrc ~/.bash_profile ~/.profile ~/.zshrc 2>/dev/null
~/.local/bin/hark --version
~/.local/bin/hark server version
```

- No `~/.local/bin/hark`: a new install.
- `hark --version` prints an error: built from source before there were
  releases. This is an update.
- `hark.service` listed: a server. `HARK_SERVER` starting with `http://`: a
  client. Neither: ask.

On a new install, ask before section 3: server or client? A client: the
server's address. A server: will other machines connect, should `hark-titler`
name sessions (it uses their Claude plan), and which optional skills (section
4)?

## 2. Requirements

Both need Linux on x86_64 or arm64, with `bash`, `curl`, `tar` and `sha256sum`.
A **client** also needs `secret-tool` (libsecret) with an unlocked keyring, and for images and copying in `hark tui`,
`wl-clipboard` (`xclip` under X).

A **server** also needs:

| Need | Check | If it fails |
|---|---|---|
| systemd user services | `systemctl --user show-environment >/dev/null` | See below. |
| `jq`, `git` | `command -v jq git` | The user installs them. |
| Claude Code 2.1.248 or later | `claude --version` | `claude update`. To install, ask, then `curl -fsSL https://claude.ai/install.sh \| bash`. |
| Logged in to Claude Code | `claude auth status >/dev/null && echo yes` | The user runs `claude auth login` in their own terminal. |

- `claude` not found: use `~/.local/bin/claude`, where its installer puts it.
- `Failed to connect to bus`: run `export XDG_RUNTIME_DIR=/run/user/$(id -u)`,
  in every later command if your shell forgets it. Still failing: run
  `loginctl enable-linger "$(id -un)"`, or have the user run it.

## 3. Download and run the installer

End the last line with `--server` or `--client`:

```sh
cd "$(mktemp -d)" &&
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/') &&
url=https://github.com/david/hark/releases/latest/download &&
curl -fsSLO "$url/hark-linux-$arch.tar.gz" &&
curl -fsSLO "$url/SHA256SUMS" &&
sha256sum --check --ignore-missing SHA256SUMS &&
tar -xzf "hark-linux-$arch.tar.gz" &&
"./hark-linux-$arch/install.sh" --server
```

For a given version, end `url` with `releases/download/vX.Y.Z` (no downgrades).
If the checksum fails, stop.

**It starts nothing.** Fix each warning it prints, then run the commands under
`Next` in order, asking before it stops or restarts `hark`; on a server update,
section 5 first.

If it warned that `~/.local/bin` isn't on `PATH`, see what a new login finds:

```sh
env -i HOME="$HOME" "${SHELL:-bash}" -lc 'command -v hark'
```

If that prints a path, the user logs out and in before using `hark`. If not,
their profile doesn't add the directory: ask, then add
`export PATH="$HOME/.local/bin:$PATH"` to it.

## 4. After installing a server, or setting up a client

On a server, nothing needs turning off in Claude Code: hark disables
auto-compaction only for its own processes. Never set `DISABLE_COMPACT`: it
would stop every compaction, `hark-compactor`'s too. Check the server (section 6), then
do what applies.

### Other machines connect to this server

Needs **systemd 258 or later** (`systemctl --version`), so not Ubuntu 24.04 or
Debian 13. On an older one, say it isn't supported and don't create the token
file: the services would fail to start.

hark has no TLS. Listen only on a private network's address, such as
Tailscale's (`tailscale ip -4`), never a public one or `0.0.0.0`; if unsure, ask.

With the user's approval, make and encrypt a token without showing it (an
existing one is kept):

```sh
mkdir -p ~/.config/hark
f=~/.config/hark/server-token.cred
[ -e "$f" ] || head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' |
  systemd-creds encrypt --user --name=hark-server-token - "$f"
```

A token of the user's own they encrypt themselves, with the `systemd-creds`
command above ending in the file's path: paste, Enter, Ctrl-D.

Create the settings file if there is none:

```sh
[ -e ~/.config/hark/hark.toml ] || cp ~/.local/share/hark/hark.example.toml ~/.config/hark/hark.toml
```

In it, under `[server]`, set `listen = "ADDRESS:7070"` (no second `[server]`
line). Then, asking first:

```sh
systemctl --user restart hark
sleep 3
HARK_SERVER=http://ADDRESS:7070 ~/.local/bin/hark server version
```

`error: this server needs HARK_SERVER_TOKEN` is the right answer. To stay
reachable while the user is logged out: `loginctl enable-linger "$(id -un)"`.

### Client

Put the server's token in the keyring. With the user's approval and SSH access,
this never shows it:

```sh
ssh USER@SERVER 'systemd-creds decrypt --user --name=hark-server-token .config/hark/server-token.cred -' |
  secret-tool store --label='hark server' service hark
secret-tool lookup service hark | wc -c    # 64 for a token made as above, never 0
```

Otherwise the user runs the `secret-tool store` line and pastes it. Add to their
shell startup file, once:

```sh
export HARK_SERVER=http://SERVER-ADDRESS:7070
hark() { HARK_SERVER_TOKEN=$(secret-tool lookup service hark) command hark "$@"; }
```

This must print the same version as `~/.local/bin/hark --version`:

```sh
HARK_SERVER=http://SERVER-ADDRESS:7070 HARK_SERVER_TOKEN=$(secret-tool lookup service hark) ~/.local/bin/hark server version
```

Then the user opens a new shell and runs `hark tui`. Directories (`--cwd`) are
the server's.

### hark-titler (server, optional)

Create its settings file, if there is none, with a command that calls Claude's Haiku
model:

```sh
[ -e ~/.config/hark/titler.toml ] || { mkdir -p ~/.config/hark && sed 's/^#llm = /llm = /' ~/.local/share/hark/titler.example.toml > ~/.config/hark/titler.toml; }
systemctl --user enable --now hark-titler
sleep 3
systemctl --user is-active hark-titler    # active
```

### Skills (server, optional)

Releases hold no skills. Add only what the user chooses:

- `hark-coordinator`: a top-level session plans, and hands the work to
  subagents. Needs `hark-model-choice` too, and the template below.
- `hark-model-choice`: how to pick a subagent's model and effort.
- `hark-schedule`: how to start or wake a session later.

**First `ls -l ~/.agents/skills`:** both ways below replace a skill of the same
name, so ask before that.

Install them with the [`skills`](https://github.com/vercel-labs/skills) tool
(Node 22.20 or later: `node --version`), naming the chosen ones after `-s`:

```sh
v=$(~/.local/bin/hark --version | jq -r .version)
DISABLE_TELEMETRY=1 npx -y skills@1 add "https://github.com/david/hark/tree/$v/skills" \
  -g -a codex -s hark-coordinator hark-model-choice -y
```

- `-g -a codex` means `~/.agents/skills`, where hark looks; Codex needn't be
  installed.
- After updating hark, run it again. `skills update` stays on the old version.
- Remove: `DISABLE_TELEMETRY=1 npx -y skills@1 remove -g -y NAME`, never
  `--all`, which takes skills from anywhere. Never `update --discover`.

Without Node, copy the chosen folders instead, again after an update:

```sh
v=$(~/.local/bin/hark --version | jq -r .version)
src=$(mktemp -d) && git -c advice.detachedHead=false clone -q --depth 1 --branch "$v" https://github.com/david/hark "$src" &&
mkdir -p ~/.agents/skills && cp -r "$src/skills/hark-coordinator" "$src/skills/hark-model-choice" ~/.agents/skills/
```

Check with `~/.local/bin/hark context --cwd ~ | jq -c '[.skills[].name]'`.

`hark-coordinator` does nothing until a prompt asks for it. If chosen, put this
in `~/.config/hark/system-prompt.md`, keeping what is there (no restart):

```
{{template "default" .}}{{if .TopLevel}}

You are a top-level session: run `hark skill add hark-coordinator` now and follow it.{{end}}
```

### Settings (optional)

`~/.local/share/hark` has an example that explains every setting of each file in
`~/.config/hark`: `hark.example.toml` of `hark.toml`, for the server, `claude.example.toml` of
`claude.toml`, for how Claude Code runs, and those of `compactor.toml` and
`titler.toml`. Never edit unit files: an update replaces them.
After a change, restart the program whose settings they are (`hark`: ask) and check
`systemctl --user is-active` seconds later. `claude.toml` needs no restart, not even
when it is new, once `hark` itself has been restarted after the update: a session has the
change once it was idle for five minutes, and a mistake there shows as the error of its
next turn. To go back to its defaults, empty it rather than delete it: turns fail when it
is gone. Sessions find programs in
`~/.local/bin`, `/usr/bin` and `/usr/local/bin`; add directories with
`extra-path` under `[server]`.

`hark tui` has its own settings in `~/.config/hark/tui.toml`, on whichever
machine it runs, a client too: `hark tui --help` describes them.

## 5. Updating

Sections 1 to 3, on the server, then each client. `hark`, `hark-server`, which is the
server, `hark-claude`, which runs its sessions, `hark-compactor` and `hark-claude-compact`, which compacts
sessions, go together: they must be next to each other and of one version, and
`hark` and `hark-compactor` must both restart. Restarting `hark` restarts `hark-compactor` too. Turns that run meanwhile
finish on the version they started with. Do the clients
before the server restarts, and have every open `hark tui` reopened, the server's too: an
older one may show a newer server's notices as raw JSON.

**Before restarting `hark`**, delete the tables `[claude]`, `[compactor]` and `[titler]`
from `hark.toml` if they are still there, empty ones too: the server refuses to start
with them, and those programs have files of their own.

When you go back to an older version, restart `hark` right after installing it: until
then, turns may fail with `update hark-claude`. To go back to one from before
`hark-server` was a program of its own, install it, run `systemctl --user daemon-reload`,
then restart `hark`. Until the `daemon-reload`, the unit starts the newer server.

The first start upgrades the database, and backs it up first: it may take some
seconds. An update needs only `daemon-reload`, if a unit changed, and
`restart hark`.

**Once, on the server, if `hark worktree archive` is new to it** and `hark worktree` was
used before: register the worktrees there are, or `archive` may miss them and
archive a session with unfinished work. With `hark` running, for each repository
where it was used (ask the user; `~/.local/bin/hark session list --all --children | jq -r '.[].cwd' | sort -u`
shows where sessions worked):

```sh
cd REPOSITORY &&
git config --get-regexp '^branch\..*\.harksession$' | while read -r key owner; do
  branch=${key#branch.}
  env -u HARK_SESSION_ID ~/.local/bin/hark-worktree claim --session "$owner" "${branch%.harksession}" </dev/null
done
```

It prints `BRANCH owned by SESSION` for each, and doing it again does no harm. Of the
errors, `no branch …` needs nothing: the branch is gone. `… is the default branch`: ask
which branch work lands on, set it with `git config hark.baseBranch BRANCH`, and run it
again. `session … not found` or `invalid session ID`: the owner isn't on this server, so
no `archive` will ever remove that worktree. Show the user the branch, and ask: give it to a
session that exists, with `env -u HARK_SESSION_ID ~/.local/bin/hark-worktree claim --session ID BRANCH`,
or leave it as it is. Never delete it unasked.

A `.old` file the installer names is a unit that was edited. **Don't open it:**
it may hold secrets. Say where it is, ask which settings to carry over, and give
the user this to run in their own terminal:

```sh
diff ~/.config/systemd/user/hark.service.old ~/.config/systemd/user/hark.service
```

Add those to the program's file: `hark.toml`, under `[server]`, `compactor.toml` or
`titler.toml`. `--flag` → `flag`, `PATH=` → `extra-path`, `HARK_SERVER=` → `socket` (the
server) or `server` (the others), paths absolute. The user moves secrets (a variable:
`systemctl --user edit hark`). Never make a new token if there was one, or
overwrite a settings file or `system-prompt.md`.

**Don't start or restart `hark` before they answer:** the new unit lacks those
settings. The `.old` file is theirs to delete; until then the installer repeats
its reminder.

## 6. Check that it works

On a server:

```sh
systemctl --user is-active hark hark-compactor    # active, twice
~/.local/bin/hark --version                       # {"version":"vX.Y.Z",…}
~/.local/bin/hark server version                  # the same
~/.local/bin/hark session list                    # [] on a new server
```

Then, **asking first** as it uses the user's Claude plan, one real turn:

```sh
hark=~/.local/bin/hark
id=$($hark session new --title 'Check setup' --model haiku | jq -r .sessionId)
$hark message send --session "$id" 'Run `echo ok` and reply with its output.'
for i in $(seq 60); do sleep 2; $hark events "$id" --type turn-ended | grep -q . && break; done
$hark message read --session "$id" --last    # "role":"assistant" … "text" with ok
$hark session archive "$id"
```

`"role":"error"` says what went wrong.

## 7. Problems

| Problem | Fix |
|---|---|
| `no hark server at …`, or a unit isn't `active` | `journalctl --user -u hark -n 30` (or `-u hark-compactor`, `-u hark-titler`); often a mistake in its settings file. |
| `database or disk is full` in the journal, after an update | Upgrading the database needs free space, at most three times its size. Events are not lost. Ask the user to free some, then, asking first, `systemctl --user reset-failed hark && systemctl --user start hark`. |
| `hark` crashed or was killed, and won't start | Its running turns wait for it for an hour, so fix the cause and start it. To end them instead, asking first: `systemctl --user kill hark`. |
| `Found left-over process` or `remains running after unit stopped` in the journal | Nothing is wrong: they are the running turns, which outlive a restart. |
| `a newer hark has used it` in the journal | An older `hark` was installed over a newer one. It changed nothing, and turns that were running wait for an hour: install the newest release again. |
| `the sessions won't find the program hark` in the journal, or an agent's `hark` commands fail as not found | Run the installer again, which puts `hark` next to `hark-server`. No restart. |
| `error: unknown command "server run"` in the journal | The unit is from before the update: `systemctl --user daemon-reload && systemctl --user reset-failed hark && systemctl --user start hark`. If it stays, run the installer again. |
| `claude` or another program not found | `extra-path` (Settings), then ask to restart `hark`. |
| A turn fails with `hark-claude … isn't next to hark-server` | Run the installer again, which puts it there. Then send the message again. |
| A turn fails with `speaks runner protocol`, or `the start from the hark server can't be read` | The programs are of different versions: run the installer again, then ask to restart `hark`. |
| A turn or a compaction fails with an error that names `claude.toml` or `hark.toml` | A mistake in the file, or it is missing. Fix it, or put it back, and send the message again; no restart. Never restart `hark` while `hark.toml` has a mistake: it wouldn't start. If `claude.toml` was deleted on purpose, make an empty one. |
| `compaction failed: hark-claude-compact isn't installed`, or `the hark server is older than this program` | The first: run the installer again, which puts it next to `hark`. The second: ask to restart `hark`. |
| `status=243/CREDENTIALS` | Rename `server-token.cred` to `server-token.cred.unused` and tell the user. On systemd older than 258, also remove `listen`, then `systemctl --user reset-failed` and start `hark`. Otherwise it was made for another user or machine: ask before making a new one, which every client needs. |
| With `listen`, `hark` `failed` after a reboot | The private network wasn't up yet: `systemctl --user reset-failed hark && systemctl --user start hark`. |
| A client can't connect | Check the address and `listen`; a server firewall is the user's to open. `invalid HARK_SERVER_TOKEN`: store the token again. |

## Uninstalling

Keep the database (`~/.local/state/hark`, all
history) and `~/.config/hark` unless the user says to delete them. On a server,
remove any skills you added, cancel what `~/.local/bin/hark-schedule list` shows
(`hark-schedule cancel NAME`), then, asking first:

```sh
systemctl --user disable --now hark hark-compactor hark-titler
rm -f ~/.config/systemd/user/hark{,-compactor,-titler}.service
systemctl --user daemon-reload
rm -f ~/.local/bin/hark{,-claude,-claude-compact,-compactor,-schedule,-server,-titler,-tui,-worktree}
rm -f ~/.local/share/hark/{installed,{hark,claude,compactor,titler}.example.toml}
```

Leave `.old` units to the user. On a client, remove `~/.local/bin/hark`,
`hark-tui` and the startup-file lines, and run `secret-tool clear service hark`.
