package main

import (
	"encoding/json/v2"
	"time"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

const eventTypes = api.EventTurnStarted + "," + api.EventTurnEnded + "," + api.EventContextWindowReported + "," +
	api.EventRunRequested + "," + api.EventRunEnded + "," + api.EventContextReplaced

// session is what the log says of one session.
type session struct {
	running     bool
	turnStarted int64
	// outdated is set when the context is replaced, as by a compaction, during a turn: the turn keeps the old context, the
	// next one doesn't.
	outdated bool
	// compacting has the run ID of each compaction from its request to its end.
	compacting map[string]bool
	window     int64
	// context is the size a compaction would shrink, or 0 when none is due before another turn ends: after a
	// compaction, done or failed, or a replaced context, the last turn's size says nothing any more.
	context int64
	// answered is the log position the turn that context comes from started at, and ended is when it ended.
	answered int64
	ended    time.Time
	// lastUse is when that turn last used the prompt cache, once it was looked up.
	lastUse time.Time
}

func (s *session) apply(e client.Event) error {
	switch e.Name() {
	case api.EventTurnStarted:
		s.running, s.outdated, s.turnStarted = true, false, e.Position
	case api.EventContextWindowReported:
		var data api.ContextWindowReported
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		s.window = data.ContextWindow
	case api.EventTurnEnded:
		s.running = false
		var data api.TurnEnded
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		ended, err := time.Parse(time.RFC3339, e.RecordedAt)
		if err != nil {
			return err
		}
		// A turn the model answered nothing in has 0 tokens: the context and the cache are as they were.
		if data.ContextTokens > 0 && !s.outdated {
			s.context, s.answered, s.ended, s.lastUse = data.ContextTokens, s.turnStarted, ended, time.Time{}
		}
	case api.EventRunRequested:
		var data api.RunRequested
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		if len(data.Command) == 0 || data.Command[0] != client.CompactProgram {
			return nil
		}
		if s.compacting == nil {
			s.compacting = map[string]bool{}
		}
		s.compacting[data.RunID] = true
	case api.EventRunEnded:
		var data api.RunEnded
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		if s.compacting[data.RunID] {
			delete(s.compacting, data.RunID)
			s.context = 0
		}
	case api.EventContextReplaced:
		s.context, s.outdated = 0, s.running
	}
	return nil
}
