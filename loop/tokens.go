package loop

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"hark/events"
)

// Tokens live only in this process: a restart invalidates them, and they never reach the event log.
type tokens struct {
	bySum map[[sha256.Size]byte]events.SessionID
}

func (t *tokens) issue(id events.SessionID) string {
	raw := make([]byte, 32)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	t.bySum[sha256.Sum256([]byte(token))] = id
	return token
}

func (t *tokens) revoke(id events.SessionID) {
	for sum, owner := range t.bySum {
		if owner == id {
			delete(t.bySum, sum)
		}
	}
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
