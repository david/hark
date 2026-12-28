package events

import (
	"crypto/sha256"
	"uuid"
)

// HashedID is the ID that a seed always gives, so what has it is recognised when it comes again.
func HashedID(seed string) uuid.UUID {
	sum := sha256.Sum256([]byte(seed))
	var id uuid.UUID
	copy(id[:], sum[:16])
	id[6] = id[6]&0x0f | 0x80
	id[8] = id[8]&0x3f | 0x80
	return id
}
