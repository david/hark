package events

type Spawner struct {
	none    bool
	session SessionID
}

func NoSpawner() Spawner {
	return Spawner{none: true}
}

func SpawnedBy(session SessionID) Spawner {
	return Spawner{session: session}
}

func (s Spawner) Session() (SessionID, bool) {
	return s.session, !s.none
}

func (s Spawner) MarshalText() ([]byte, error) {
	if s.none {
		return []byte("none"), nil
	}
	return s.session.MarshalText()
}

func (s *Spawner) UnmarshalText(raw []byte) error {
	if string(raw) == "none" {
		*s = NoSpawner()
		return nil
	}
	id, err := ParseSessionID(string(raw))
	if err != nil {
		return err
	}
	*s = SpawnedBy(id)
	return nil
}
