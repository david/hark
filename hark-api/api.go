// Package api is what hark's server and its clients send each other over HTTP, as far as it could go wrong unnoticed: a
// client that reads a field by a name that the server doesn't use just reads nothing. It uses only the standard library.
//
// It has the requests that more than one program makes, the names of the headers, and what clients read of the answers
// and the events. The server sends more than that, from types of its own. The package recorded has all it sends, and
// tests hold this package to it. A field that no client reads isn't here, as it would only be one more that a client
// can fail on, nor is a request that only one command makes, as the server refuses what it doesn't know.
//
// # What may change
//
// Until hark 1.0, fields and types may be renamed or removed. From then on they are only added to.
//
//   - A client ignores a field, a type of event and a word that it doesn't know. The server may be newer.
//   - The server refuses a request with a field that it doesn't know with status 400, and a route with 404. A client may be
//     newer too: it is updated before the server restarts. What an older server may safely ignore goes in a header, as
//     HeaderWindow and HeaderSchedule do.
//   - There is no version number until ignoring something new would do the wrong thing. GET /version names the build.
package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// The headers of a request. A session's commands have the token of their session, which says who they are. A client
// outside a session may name itself, the window it is in, or the schedule that its message is from, as NAME:WHY.
const (
	HeaderSessionToken = "Hark-Session-Token"
	HeaderClient       = "Hark-Client"
	HeaderWindow       = "Hark-Window"
	HeaderSchedule     = "Hark-Schedule"
)

// Error is the answer of a request that failed, and the data of the frame named error that ends a stream that did.
type Error struct {
	Error string `json:"error"`
}

// Or is a value, if Known, and otherwise something else in its place, such as "none" or "unknown". A value that is
// missing or can't be read isn't Known either, so that none of these passes for a zero.
type Or[T any] struct {
	Value T
	Known bool
}

func (o *Or[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	*o = Or[T]{}
	var value T
	if raw.Kind() != 'n' && json.Unmarshal(raw, &value, dec.Options()) == nil {
		*o = Or[T]{Value: value, Known: true}
	}
	return nil
}
