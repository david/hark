package protocol

const (
	// OrderWelcome comes first on each connection.
	OrderWelcome = "welcome"
	// OrderTurn starts a turn. The server gives one only after the end of the last was recorded.
	OrderTurn = "turn"
	// OrderInterrupt asks the turn TurnID to stop soon; one that isn't running is ignored.
	OrderInterrupt = "interrupt"
	// OrderStop ends the turn, if one runs, and then the runner.
	OrderStop = "stop"
)

// Order is something that holds from then on, so an order that comes again changes nothing. A runner ignores a type that it
// doesn't know: the server may be newer.
type Order struct {
	Type   string `json:"type"`
	TurnID string `json:"turnId,omitempty"`
	Turn   *Turn  `json:"turn,omitempty"`
}

// Turn's Window is the one its commands get as HARK_WINDOW_ID, if any.
type Turn struct {
	Input  TurnInput `json:"input"`
	Window string    `json:"window,omitempty"`
}

// TurnInput's Missed are earlier turns the runtime may never have received, oldest first. It gives them to the model
// before the messages; of those that a text it sends with them, the Resume's, already tells of, only the images.
type TurnInput struct {
	TurnID     string         `json:"turnId"`
	TurnNumber int            `json:"turnNumber"`
	Missed     []MissedTurn   `json:"missed,omitempty"`
	Messages   []InputMessage `json:"messages"`
}

// MissedTurn's Note tells the model how the turn ended and whether its messages still count.
type MissedTurn struct {
	Number   int            `json:"number"`
	Note     string         `json:"note"`
	Messages []InputMessage `json:"messages"`
}

type InputMessage struct {
	MessageID string       `json:"messageId"`
	From      string       `json:"from"`
	Text      string       `json:"text"`
	Images    []InputImage `json:"images,omitempty"`
}

// InputImage is an image a message carries: n in its [image n] tag, its media type and its bytes.
type InputImage struct {
	Number    int    `json:"number"`
	MediaType string `json:"mediaType"`
	Data      []byte `json:"data"`
}
