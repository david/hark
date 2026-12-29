package protocol

import "encoding/json/jsontext"

// Start is all a runner is given when it starts. It holds secrets, so it is never in arguments, logs or the environment.
type Start struct {
	Contact

	// Runtime is the name of the one to run, as a program may have several.
	Runtime string `json:"runtime"`
	// ConfigFile is the path of the hark.toml that the server read when it started, empty when there was none. It has only
	// the server's settings, and hark-claude doesn't read it.
	ConfigFile string `json:"configFile"`
	// ConfigDir is the directory for settings files, each program's its own: a program that looked elsewhere could find
	// another server's. It is empty in version 1, and when the server has none.
	ConfigDir string `json:"configDir"`
	// ConfigFiles are the names of the *.toml files that the server has seen in ConfigDir. One that is missing now is an
	// error, not a reason to run on defaults.
	ConfigFiles []string `json:"configFiles"`
	Session     Session  `json:"session"`

	// Token and Parent are what the session's commands get as HARK_SESSION_TOKEN and HARK_PARENT_ID, the last empty
	// when no session spawned it.
	Token  string `json:"token"`
	Parent string `json:"parent"`
	// HarkPath is the program that runs each command. It is first on the PATH of the commands, for hark next to it.
	HarkPath   string       `json:"harkPath"`
	Middleware []Middleware `json:"middleware"`
	MaxOutput  int64        `json:"maxOutput"`
	SpillDir   string       `json:"spillDir"`
	// TimeoutMs is how long a command may run. When it is 0, as from a server that doesn't know it, hark-server mw exec
	// gets no --timeout and uses its own default.
	TimeoutMs int64 `json:"timeoutMs"`
	// TextFlushMs is how long the runner may gather a reply's text before it sends it.
	TextFlushMs int64 `json:"textFlushMs"`
	// PatienceMs is how long the runner goes on without a server.
	PatienceMs int64 `json:"patienceMs"`
}

// Contact is the part of a Start that is the same in every version of the protocol, Protocol being the server's. So a
// runner that doesn't know that version can still tell the server so.
type Contact struct {
	Protocol int    `json:"protocol"`
	ID       string `json:"id"`
	Secret   string `json:"secret"`
	Socket   string `json:"socket"`
}

// Session is the session that a runner is for. Options are the runtime's own.
type Session struct {
	SessionID    string         `json:"sessionId"`
	Model        string         `json:"model"`
	Effort       string         `json:"effort"`
	Cwd          string         `json:"cwd"`
	SystemPrompt string         `json:"systemPrompt"`
	Options      jsontext.Value `json:"options"`
	Resume       Resume         `json:"resume"`
}

// Resume is what a runtime needs to continue a session: the runtime session to resume, or "none", and hark's history
// before the current turn as a checkpoint text, for when it can't be resumed.
//
// Start is empty when the session already runs on that runtime session. Otherwise the first turn reports a binding with
// this start, and gives the model Briefing, if any, before its messages: what happened that the runtime session doesn't
// have. Copy has the turn run on a copy of the runtime session, which stays as it is; it needs a Start.
//
// Note goes before all of that, whenever the first turn reports a binding, also of a new runtime session. Before is the
// number of the turn the session was opened for: Checkpoint and Briefing tell of the turns before it, lost ones
// included, and Note of none.
type Resume struct {
	RuntimeSessionID string `json:"runtimeSessionId"`
	Checkpoint       string `json:"checkpoint"`
	Start            string `json:"start"`
	Copy             bool   `json:"copy"`
	Note             string `json:"note"`
	Briefing         string `json:"briefing"`
	Before           int    `json:"before"`
}

// Middleware is one that wraps each command, the first the outermost: a program, or a snippet for sh.
type Middleware struct {
	Program string `json:"program,omitempty"`
	Sh      string `json:"sh,omitempty"`
}
