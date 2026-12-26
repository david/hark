// Package protocol is what a server and a runner send each other. It uses only the standard library.
//
// The server starts the runner as PROGRAM runner, writes one Start to its stdin and closes that. From then on the runner
// calls the server, on its Unix socket: it gets Orders, and sends a Record of each thing that happens. It runs each
// command of the session with
//
//	HARKPATH mw exec --max-output BYTES [--spill-dir DIR]
//
// inside the middleware, with this request on stdin, and this response on stdout:
//
//	{"command":"…","description":"…","env":{"NAME":"VALUE"},"stdin":"…","session":"…"}
//	{"exitCode":0,"stdout":"…","stderr":"…"}
//
// # What may change
//
// After an update, a server talks to runners of the version before, and a running turn's next command already gets the
// new hark mw exec. So what a server and a runner say may only grow: fields and types are added, and what is there keeps its name and
// its meaning. These never change:
//
//   - OrdersPath with its TurnParameter, RecordsPath, and the secret as a Bearer token;
//   - the status 401 for a runner that the server doesn't know, which then ends;
//   - OrderWelcome as the first order, and OrderStop;
//   - Seq, and that a record is sent again until it is answered;
//   - RecordTurnEnded and RecordClosed, and how each names its turn;
//   - what an order or a record type, or one of their fields, means;
//   - the Contact in a Start;
//   - the arguments of hark mw exec.
//
// The JSON of hark mw exec can't even grow. It and the runner, which may be of different versions, both refuse a field
// that they don't know, so a new one would fail every later command of a running turn.
//
// A runner ignores an order that it doesn't know. In a start, an order, a record and an answer, a field that isn't known is
// ignored. A server answers a record that it doesn't know
// with Failed. When ignoring something new would do the wrong thing, Version rises, and a runner that doesn't know it
// fails its first turn with the error of Check, and answers the next with RecordClosed.
//
// The rest of a Start is still free to change, as each server starts only the program that it is itself. Once it starts
// another, the Start may only grow too.
//
// The package conversations has what past versions said, and today's server and runner are tested with it.
package protocol

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/url"
	"strings"
)

// Command is the argument that the server starts a runner's program with.
const Command = "runner"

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
