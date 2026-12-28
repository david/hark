package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

type ForkPoint struct {
	none     bool
	session  SessionID
	position int64
}

func NotForked() ForkPoint {
	return ForkPoint{none: true}
}

func ForkedAt(session SessionID, position int64) (ForkPoint, error) {
	if position < 1 {
		return ForkPoint{}, errors.New("fork position must be at least 1")
	}
	return ForkPoint{session: session, position: position}, nil
}

func (f ForkPoint) Session() (SessionID, bool) {
	return f.session, !f.none
}

// Position is the last event of the session it was forked from that a fork has, or 0 for a session that is no fork.
func (f ForkPoint) Position() int64 {
	return f.position
}

type forkPointJSON struct {
	SessionID SessionID `json:"sessionId"`
	Position  int64     `json:"position"`
}

func (f ForkPoint) MarshalJSONTo(enc *jsontext.Encoder) error {
	if f.none {
		return enc.WriteToken(jsontext.String("none"))
	}
	return json.MarshalEncode(enc, forkPointJSON{SessionID: f.session, Position: f.position})
}

func (f *ForkPoint) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "none" {
			return errors.New(`fork point must be "none" or {"sessionId","position"}`)
		}
		*f = NotForked()
		return nil
	}
	var raw forkPointJSON
	if err := json.UnmarshalDecode(dec, &raw, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	if raw.SessionID == (SessionID{}) {
		return errors.New("fork point has no sessionId")
	}
	point, err := ForkedAt(raw.SessionID, raw.Position)
	if err != nil {
		return err
	}
	*f = point
	return nil
}
