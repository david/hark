# hark

hark is a small harness for coding agents. A server on your machine runs
Claude Code sessions, and one command, `hark`, drives them: you, your scripts
and the agents themselves all use it the same way. An agent can start other
agents, give them work and hear when they finish.

It's a personal tool, built for one person's daily work on Linux and shared as
is. It may change in any way at any time, and there is no promise of support.

## Example

With the server running (`hark server run`):

```sh
id=$(hark session new --title "Explain the tests" --cwd ~/code/app | jq -r .sessionId)
hark message send --session "$id" "How are the tests organised?"
hark events "$id" --follow                  # watch it work; Ctrl-C stops watching
hark message read --session "$id" --last | jq -r .text
```

`hark tui "$id"` opens the same session in a terminal UI, and `hark --help`
leads to everything else.

## How it's built

hark is written in Go. The server records everything that happens in an event
log in SQLite, and the command line and the terminal UI are clients of its HTTP
API. Claude Code runs the agent loop with a single tool, `bash`, which hark
runs and records.

- [INSTALL.md](INSTALL.md): how to install it and set it up.
- [doc/overview.md](doc/overview.md): the principles and the design.
- [doc/decisions.md](doc/decisions.md): the reasons behind it.

## Claude

hark isn't affiliated with or endorsed by Anthropic.

- It runs the unmodified Claude Code that you installed and signed in to
  yourself. It never asks for, reads or stores your Claude login.
- What sessions use counts against your own Claude plan or API key.
- You're responsible for following Anthropic's terms. Start with
  [Claude Code's legal page](https://code.claude.com/docs/en/legal-and-compliance).
  Among other things, it says that plan limits assume ordinary, individual use,
  and that developers building products or services should use API keys.
- hark runs Claude Code through `claude -p`. How that counts towards a plan, or
  is billed, may change:
  [Anthropic's help page](https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan)
  has the current state.
- Some parts use Claude while you're away: `hark-compactor` compacts sessions,
  `hark-titler` names them with the command you give it, which can be `claude`,
  and `hark schedule` starts or wakes sessions at a set time or once a check
  passes. Each runs only if you set it up.

## Security

- **There is no sandbox.** Agents run any command as your user, without asking
  first. They can read, change and delete whatever you can.
- **The server token gives that same access to whoever has it.** By default the
  server listens only on a Unix socket that only your user can open. If you let
  other machines connect, it uses plain HTTP, with no encryption of its own: do
  that only on a private network, with a long random token, such as the output
  of `openssl rand -hex 32`.
- **Session tokens aren't a security boundary.** They keep sessions from being
  mixed up with each other. Any process of your user can read them.

## Credits

The way hark runs Claude Code, and many of the settings it uses for that,
follow [OpenCode](https://github.com/sst/opencode) (MIT).

## Licence

[MIT](LICENSE)
