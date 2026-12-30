package api

import "encoding/json/jsontext"

// NewSession asks for a session. What is empty is up to the server. NoParent makes a session that a session asks for a
// top-level one.
type NewSession struct {
	Title        string `json:"title"`
	Runtime      string `json:"runtime"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Cwd          string `json:"cwd"`
	SystemPrompt string `json:"systemPrompt"`
	Script       string `json:"script"`
	NoParent     *bool  `json:"noParent,omitempty"`
}

type CreatedSession struct {
	SessionID string `json:"sessionId"`
}

// Session is one session. Title is empty when it has none, as SpawnedBy is "none". Home is the home folder of the
// server's user.
type Session struct {
	SessionID      string             `json:"sessionId"`
	Title          string             `json:"title"`
	Runtime        string             `json:"runtime"`
	Model          string             `json:"model"`
	Effort         string             `json:"effort"`
	Cwd            string             `json:"cwd"`
	SystemPrompt   string             `json:"systemPrompt"`
	SpawnedBy      string             `json:"spawnedBy"`
	Status         string             `json:"status"`
	RuntimeSession Or[RuntimeSession] `json:"runtimeSession"`
	Home           string             `json:"home"`
}

// RuntimeSession is the runtime's own session that holds the conversation, up to a position of the log.
type RuntimeSession struct {
	ID   string `json:"id"`
	UpTo int64  `json:"upTo"`
}

// ListedSession is a row of the session list. Position is where the list was read in the event log, the same on every row.
type ListedSession struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	SpawnedBy string `json:"spawnedBy"`
	Status    string `json:"status"`
	Archived  bool   `json:"archived"`
	Waiting   int    `json:"waiting"`
	Position  int64  `json:"position"`
}

// SendMessage is a message for a session. Its images are those that its text has tags of.
type SendMessage struct {
	Text   string  `json:"text"`
	Images []Image `json:"images,omitempty"`
}

// Image is sent with a message: n in its [image n] tag, and its bytes.
type Image struct {
	Number int    `json:"number"`
	Data   []byte `json:"data"`
}

type SentMessage struct {
	MessageID string `json:"messageId"`
}

type NextImage struct {
	NextImage int `json:"nextImage"`
}

type Interrupted struct {
	Interrupted bool `json:"interrupted"`
}

// ArchivedSession has the sessions that a request archived, the one that it named first.
type ArchivedSession struct {
	SessionID string   `json:"sessionId"`
	Status    string   `json:"status"`
	Archived  []string `json:"archived"`
}

// AppendEvent records an event of a client's own, whose type starts with "client:". With a Window it is sent to that one
// instead, and stored nowhere.
type AppendEvent struct {
	Type    string         `json:"type"`
	Payload jsontext.Value `json:"payload"`
	Window  string         `json:"window,omitempty"`
}

// RequestRun has the server run a command once a session's turn has ended, which is the only thing to wait for: After is
// "turn-ended". Without a Cwd it runs in the server's home.
type RequestRun struct {
	After        string   `json:"after"`
	HoldNextTurn bool     `json:"holdNextTurn"`
	Command      []string `json:"command"`
	Cwd          string   `json:"cwd"`
}

// RequestedRun has the position in the log of the run-requested event.
type RequestedRun struct {
	RunID    string `json:"runId"`
	Position int64  `json:"position"`
}

// ReplacedContext has the position in the log of the context-replaced event.
type ReplacedContext struct {
	Position int64 `json:"position"`
}

// Context is what a new session would get.
type Context struct {
	Cwd string `json:"cwd"`
}

// LoadedText is a file or a skill that a session loads.
type LoadedText struct {
	Path string `json:"path"`
	Text string `json:"text"`
}
