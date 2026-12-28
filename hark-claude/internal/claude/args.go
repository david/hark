package claude

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/david/hark/hark-runner/protocol"
)

// args are the flags the Agent SDK builds for OpenCode's options, plus -p, which stream-json needs.
func (r *Runtime) args(spec protocol.Session, start start) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--model", spec.Model,
		"--tools=",
		"--allowedTools", toolName,
		"--strict-mcp-config",
		"--setting-sources=",
		"--settings", `{"disableAllHooks":true}`,
		"--permission-mode", "dontAsk",
	}
	args = append(args, "--thinking=adaptive", "--thinking-display", "summarized")
	if spec.Effort != "" && spec.Effort != "default" {
		args = append(args, "--effort", spec.Effort)
	}
	switch {
	case start.forkOf != "":
		return append(args, "--resume", start.forkOf, "--fork-session", "--session-id", start.sessionID)
	case start.resume:
		return append(args, "--resume", start.sessionID)
	}
	return append(args, "--session-id", start.sessionID)
}

// unset would change how claude behaves for hark: a simple mode that skips OAuth, an effort or tool timeout from the shell.
// CLAUDE_CODE_EFFORT_LEVEL in particular overrides --effort, which would defeat the session's own level.
// CLAUDE_CODE_ENTRYPOINT is never set, so Claude Code's own label applies: doc/overview.md, Account safety.
// What a shell keeps for itself differs between the server and a program it runs, whose claude must get the same.
var unset = []string{"CLAUDE_CODE_SIMPLE", "CLAUDE_CODE_EFFORT_LEVEL", "MCP_TOOL_TIMEOUT", "CLAUDE_CODE_ENTRYPOINT", "PWD", "OLDPWD", "SHLVL", "_"}

func (r *Runtime) configDir() string {
	env := r.env()
	for i := len(env) - 1; i >= 0; i-- {
		if dir, ok := strings.CutPrefix(env[i], "CLAUDE_CONFIG_DIR="); ok && dir != "" {
			return dir
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// hasTranscript looks for the session's transcript in any project folder, so it doesn't depend on how Claude names them.
// Only its existence is checked; hark never reads Claude's files. An ID may have been handed over by any program, so one
// that is no plain file name has none: as a pattern it could match another session's.
func (r *Runtime) hasTranscript(claudeID string) bool {
	if strings.ContainsAny(claudeID, `*?[\/`) {
		return false
	}
	paths, _ := filepath.Glob(filepath.Join(r.configDir(), "projects", "*", claudeID+".jsonl"))
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

func (r *Runtime) env() []string {
	base := r.cfg.BaseEnv
	if base == nil {
		base = os.Environ()
	}
	var env []string
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "HARK_") || slices.Contains(unset, name) {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, r.cfg.Env...)
	if r.cfg.ConfigDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+r.cfg.ConfigDir)
	}
	env = append(env,
		"CLAUDE_CODE_DISABLE_CLAUDE_MDS=1",
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
		"ENABLE_TOOL_SEARCH=false",
		"CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1",
		"CLAUDE_CODE_ENABLE_AWAY_SUMMARY=0",
		// Never DISABLE_COMPACT: it turns off /compact too, which a program may send to a Copy.
		"DISABLE_AUTO_COMPACT=1",
		"MAX_MCP_OUTPUT_TOKENS="+strconv.FormatInt(r.cfg.resultLimit(), 10),
	)
	return env
}
