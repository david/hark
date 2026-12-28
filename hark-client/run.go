package client

import (
	"context"
	"net/http"
	"net/url"

	api "github.com/david/hark/hark-api"
)

// CompactProgram is the program that hark run starts to compact a session, given the session's ID. It is not part of
// the server, which knows nothing of it.
const CompactProgram = "hark-claude-compact"

// CompactCommand is the command that compacts a session.
func CompactCommand(sessionID string) []string {
	return []string{CompactProgram, sessionID}
}

// Compact has the server compact a session once none of its turns runs. How it went is in the run's run-ended event.
func (c *Client) Compact(ctx context.Context, id string) (api.RequestedRun, error) {
	var run api.RequestedRun
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/runs", CompactRun(id), &run)
	return run, err
}

// CompactRun is the request to run CompactCommand, in the server's home directory, as the command needs none.
func CompactRun(sessionID string) api.RequestRun {
	return api.RequestRun{After: "turn-ended", Command: CompactCommand(sessionID)}
}
