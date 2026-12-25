package client

// CompactProgram is the program that hark run starts to compact a session, given the session's ID. It is not part of
// the server, which knows nothing of it.
const CompactProgram = "hark-claude-compact"

// CompactCommand is the command that compacts a session.
func CompactCommand(sessionID string) []string {
	return []string{CompactProgram, sessionID}
}
