package api

import "encoding/json/jsontext"

// Event is one of the log, or a transient one, which the server doesn't store: that has no position, 0 here.
type Event struct {
	Position   int64          `json:"position"`
	Type       string         `json:"type"`
	Data       jsontext.Value `json:"data"`
	Metadata   jsontext.Value `json:"metadata"`
	RecordedAt string         `json:"recordedAt"`
}
