package events

import (
	"fmt"
	"uuid"
)

func newUUID(kind string, id uuid.UUID) (uuid.UUID, error) {
	if id == uuid.Nil() {
		return uuid.UUID{}, fmt.Errorf("%s ID is the nil UUID", kind)
	}
	return id, nil
}

func parseUUID(kind, raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("invalid %s ID %q", kind, raw)
	}
	return newUUID(kind, id)
}
