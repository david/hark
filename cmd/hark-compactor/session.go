package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"time"

	"hark/client"
)

const eventTypes = "turn-started,turn-ended,context-window-reported,compaction-requested,compaction-failed,session-compacted,context-replaced"

// session is what the log says of one session.
type session struct {
	running     bool
	turnStarted int64
	// outdated is set when a compaction finishes, or the context is replaced, during a turn: the turn keeps the old
	// context, the next one doesn't.
	outdated bool
	// compacting is from a compaction's request to its end.
	compacting bool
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
	case "turn-started":
		s.running, s.outdated, s.turnStarted = true, false, e.Position
	case "context-window-reported":
		var data struct {
			ContextWindow int64 `json:"contextWindow"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		s.window = data.ContextWindow
	case "turn-ended":
		s.running = false
		var data struct {
			ContextTokens int64 `json:"contextTokens"`
		}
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
	case "compaction-requested":
		s.compacting = true
	case "compaction-failed":
		s.compacting, s.context = false, 0
	case "context-replaced":
		s.context, s.outdated = 0, s.running
	case "session-compacted":
		var data struct {
			Fork jsontext.Value `json:"fork"`
		}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		// Without a fork, Claude Code compacted by itself during the turn, whose end tells the new size.
		if data.Fork.Kind() == '{' {
			s.compacting, s.context, s.outdated = false, 0, s.running
		}
	}
	return nil
}
