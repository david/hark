package client

import (
	"context"
	"net/http"
	"net/url"
)

// CompactProgram is the program that hark run starts to compact a session, given the session's ID. It is not part of
// the server, which knows nothing of it.
const CompactProgram = "hark-claude-compact"

// CompactCommand is the command that compacts a session.
func CompactCommand(sessionID string) []string {
	return []string{CompactProgram, sessionID}
}

// Run is a command that waits for a session's turn to end, and the log position of its run-requested event.
type Run struct {
	RunID    string `json:"runId"`
	Position int64  `json:"position"`
}

// Compact has the server compact a session once none of its turns runs. How it went is in the run's run-ended event.
func (c *Client) Compact(ctx context.Context, id string) (Run, error) {
	var run Run
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/runs", CompactRun(id), &run)
	return run, err
}

// CompactRun is the request to run CompactCommand, in the server's home directory, as the command needs none.
func CompactRun(sessionID string) map[string]any {
	return map[string]any{"after": "turn-ended", "holdNextTurn": false, "command": CompactCommand(sessionID), "cwd": ""}
}
