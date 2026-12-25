package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type group struct {
	name    string
	summary string
}

var groups = []group{
	{"session", "create, fork, inspect, title, compact, interrupt, kill and archive sessions; subscribe to their events"},
	{"message", "give a session a message; read its replies"},
	{"events", "a session's raw event log, or every session's; --follow for live; events append: record your own client:NAME event"},
	{"run", "run a command once a session's turn has ended, such as one that forks yourself"},
	{"context", "what a new session in DIR would load; context add FILE: load a file, get its changes; context replace: give a session a summary in place of its history"},
	{"skill", "skill add NAME: load a skill's instructions"},
	{"mw", "try bash middleware; mw exec is the innermost step the server runs"},
	{"server", "server run: the user starts it (systemd), agents don't; server version: the running one's (hark --version: this program's)"},
}

func isHelp(arg string) bool {
	return arg == "-h" || arg == "-help" || arg == "--help"
}

func findGroup(name string) (group, bool) {
	for _, g := range groups {
		if g.name == name {
			return g, true
		}
	}
	return group{}, false
}

func groupCommands(name string) []command {
	var cmds []command
	for _, cmd := range commands {
		if strings.Fields(cmd.name)[0] == name && !cmd.hidden {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

func usage() string {
	var b strings.Builder
	b.WriteString(`hark: create and drive agent sessions. Output is JSON (context add, skill add: text).
Errors: stderr "error: ...", exit 1; bad usage: exit 2 and that command's usage.
Next: hark GROUP --help lists a group's commands; hark GROUP CMD --help has
the details (events, run and context are commands: hark events --help).

`)
	for _, g := range groups {
		fmt.Fprintf(&b, "%-9s %s\n", g.name, g.summary)
	}
	if ext := externals(); len(ext) > 0 {
		b.WriteString("\nExternal (hark NAME runs hark-NAME from PATH; hark NAME --help):\n")
		for _, e := range ext {
			fmt.Fprintln(&b, strings.TrimRight(fmt.Sprintf("  %-9s %s", e.name, e.summary), " "))
		}
	}
	b.WriteString(`
Env: HARK_SERVER         socket (default $XDG_RUNTIME_DIR/hark.sock) or http://host:port
     HARK_SERVER_TOKEN   bearer token, sent only to an http:// HARK_SERVER
     HARK_CLIENT         label for callers outside sessions, recorded with their events
     HARK_SESSION_ID, HARK_SESSION_TOKEN   set in a session; never print the token
     HARK_WINDOW_ID      set in a turn if the client that sent its message named its window (hark events append --help)
`)
	return b.String()
}

func groupUsage(g group) string {
	cmds := groupCommands(g.name)
	var b strings.Builder
	fmt.Fprintf(&b, "hark %s: %s\nNext: hark %s CMD --help has a command's flags, output and edge cases.\n", g.name, g.summary, g.name)
	for _, cmd := range cmds {
		fmt.Fprintf(&b, "\n%s\n    %s\n", cmd.synopsis(), cmd.summary)
	}
	return b.String()
}

type externalCommand struct {
	name    string
	summary string
}

// externals runs each hark-NAME --help so an agent can tell which one it needs without reading every help.
func externals() []externalCommand {
	var found []externalCommand
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "hark-*"))
		slices.Sort(matches)
		for _, path := range matches {
			name := strings.TrimPrefix(filepath.Base(path), "hark-")
			if seen[name] || !isExternalName(name) {
				continue
			}
			if info, err := os.Stat(path); err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			seen[name] = true
			found = append(found, externalCommand{name, externalSummary(path, name)})
		}
	}
	slices.SortFunc(found, func(a, b externalCommand) int { return strings.Compare(a.name, b.name) })
	return found
}

func isExternalName(name string) bool {
	if name == "" || strings.ContainsAny(name, ". ") {
		return false
	}
	for _, cmd := range commands {
		if strings.Fields(cmd.name)[0] == name {
			return false
		}
	}
	return true
}

func externalSummary(path, name string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--help")
	out, _ := cmd.Output()
	first, _, _ := strings.Cut(string(out), "\n")
	first = strings.TrimSpace(first)
	if rest, ok := strings.CutPrefix(first, "hark "+name+": "); ok {
		return strings.TrimSuffix(rest, ".")
	}
	if strings.HasPrefix(first, "Usage:") {
		return ""
	}
	return first
}

// systemPromptCommands is the commands block of a top-level session's system prompt: the same synopses and summaries
// as hark GROUP --help, for the commands marked inSystemPrompt.
func systemPromptCommands() string {
	var b strings.Builder
	b.WriteString("## Commands\n")
	for _, cmd := range commands {
		if cmd.inSystemPrompt && !cmd.hidden {
			fmt.Fprintf(&b, "\n- `%s`\n  %s", cmd.synopsis(), cmd.summary)
		}
	}
	b.WriteString("\n\n`hark --help` lists the rest.")
	return b.String()
}
