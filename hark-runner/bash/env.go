package bash

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// What only a command that hark run starts gets: the server's limit of a command's output in bytes, and of a Start the
// ConfigFile, the ConfigDir and the ConfigFiles, these separated like the directories of PATH.
const (
	MaxOutputVariable   = "HARK_MAX_OUTPUT"
	ConfigVariable      = "HARK_CONFIG"
	ConfigDirVariable   = "HARK_CONFIG_DIR"
	ConfigFilesVariable = "HARK_CONFIG_FILES"
)

var agentVariables = []string{"HARK_SESSION_ID", "HARK_SERVER", "HARK_SESSION_TOKEN", "HARK_PARENT_ID", "HARK_TOOL_CALL_ID", "HARK_WINDOW_ID", "HARK_CLIENT", "HARK_SERVER_TOKEN", "HARK_RUN_ID", ConfigVariable, ConfigDirVariable, ConfigFilesVariable, MaxOutputVariable}

// CommandEnv is what every command that hark runs gets: the server's environment, without what belongs to one session or
// to the server alone.
func CommandEnv(base []string, harkPath, socket string) []string {
	var env []string
	path := filepath.Dir(harkPath)
	for _, entry := range base {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case name == "PATH":
			path += string(os.PathListSeparator) + value
		case !slices.Contains(agentVariables, name):
			env = append(env, entry)
		}
	}
	return append(env, "PATH="+path, "HARK_SERVER="+socket)
}

// SessionEnv adds what a session's own commands get. parent is empty when no session spawned it.
func SessionEnv(env []string, session, token, parent string) []string {
	env = append(env, "HARK_SESSION_ID="+session, "HARK_SESSION_TOKEN="+token)
	if parent != "" {
		env = append(env, "HARK_PARENT_ID="+parent)
	}
	return env
}
