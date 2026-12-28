package loop

import (
	"crypto/sha256"

	"github.com/david/hark/hark-server/internal/events"
)

// Tokens never reach the event log. The database has the sums of those that runners got, so that the commands of a turn
// can go on with theirs after a restart.
type tokens struct {
	bySum map[[sha256.Size]byte]events.SessionID
}

func (t *tokens) issue(id events.SessionID) string {
	token := newSecret()
	t.bySum[sha256.Sum256([]byte(token))] = id
	return token
}

// revoke returns the sums of the tokens that the session had.
func (t *tokens) revoke(id events.SessionID) [][]byte {
	var revoked [][]byte
	for sum, owner := range t.bySum {
		if owner == id {
			delete(t.bySum, sum)
			revoked = append(revoked, sum[:])
		}
	}
	return revoked
}

// drop revokes one token, and leaves the session's others.
func (t *tokens) drop(token string) {
	delete(t.bySum, sha256.Sum256([]byte(token)))
}

func (m *Manager) SessionFor(token string) (events.SessionID, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.tokens.bySum[sha256.Sum256([]byte(token))]
	return id, ok
}
