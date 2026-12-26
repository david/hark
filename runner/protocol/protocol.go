// Package protocol is what a server and a runner send each other. The server starts a runner and writes one Start to its
// stdin. From then on the runner calls the server, on its Unix socket: it gets Orders, and sends a Record of each thing
// that happens.
package protocol

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/url"
	"strings"
)

// The endpoints of the server for a runner, which gives its secret as a Bearer token. OrdersPath answers a GET with the
// orders as they come, JSON values one after the other. RecordsPath takes a Record as a POST, and answers with an Answer.
const (
	OrdersPath  = "/runners/{id}/orders"
	RecordsPath = "/runners/{id}/records"
	// TurnParameter is in the query of OrdersPath: the last turn that the runner was given, which the server then doesn't
	// give again.
	TurnParameter = "turn"
)

// PathFor is one of the paths above for the runner id.
func PathFor(path, id string) string {
	return strings.ReplaceAll(path, "{id}", url.PathEscape(id))
}

// Encode and Decode are for all that a server and a runner send each other. A command or a runtime may write any bytes,
// and text that isn't UTF-8 must not cost the turn its end. Durations are only in a runtime's settings.
func Encode(v any) ([]byte, error) {
	return json.Marshal(v, jsonv1.FormatDurationAsNano(true), jsontext.AllowInvalidUTF8(true))
}

func Decode(data []byte, v any) error {
	return json.Unmarshal(data, v, jsonv1.FormatDurationAsNano(true))
}
