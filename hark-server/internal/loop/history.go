package loop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

// Transcript is a session's conversation as text, and the position it reaches, which a replacement of its context can
// then stand for. Shortened says that it was too long for one, and that the text marks what it leaves out.
type Transcript struct {
	UpTo      int64  `json:"upTo"`
	Shortened bool   `json:"shortened"`
	Text      string `json:"text"`
}

// fitMargin is room for the line that says how many turns were left out, and for the newline that jq -r adds.
const fitMargin = 1 << 10

type ErrNoHistory struct {
	SessionID events.SessionID
}

func (e ErrNoHistory) Error() string {
	return fmt.Sprintf("session %s has no turn yet that the model is known to have received", e.SessionID)
}

type ErrCannotFit struct {
	SessionID events.SessionID
}

func (e ErrCannotFit) Error() string {
	return fmt.Sprintf("the history of session %s can't be shortened to %d bytes (300 KB): the replacement it starts with, or its last turn, leaves no room; try --all, or shorten it yourself", e.SessionID, events.MaxReplacementBytes)
}

// TranscriptOptions' All tells of every turn, also those that a replacement covers. Fit shortens the turns, the oldest
// first, as far as is needed for the text to be a replacement itself.
type TranscriptOptions struct {
	All, Fit bool
}

// ReadTranscript tells of the turns up to the last one that the runtime surely received, in full but for the output of
// commands. Those after it are still to be told to the model, so no replacement may stand for them. When the context was
// replaced with a text, it starts with that instead of the turns that one covers.
func ReadTranscript(ctx context.Context, store *core.EventStore, session events.SessionID, options TranscriptOptions) (Transcript, error) {
	history, err := conversationEvents(ctx, store, session)
	if err != nil {
		return Transcript{}, err
	}
	var t Transcript
	var after int64
	start := ""
	for _, stored := range history {
		if stored.Type != (events.TurnEnded{}).Type() {
			continue
		}
		e, err := core.Decode[events.TurnEnded](stored.Data)
		if err != nil {
			return Transcript{}, err
		}
		if e.Prompt != events.PromptUnconfirmed {
			t.UpTo = stored.Position
		}
	}
	replaced, reached, err := replacementBefore(history, events.TurnID{})
	if err != nil {
		return Transcript{}, err
	}
	// A replacement may reach past that turn's end, and the next one has to reach as far.
	t.UpTo = max(t.UpTo, reached)
	if replaced != nil && !options.All {
		after = replaced.upTo
		start = strings.TrimRight(replaced.text, "\n") + "\n"
	}
	history = slices.DeleteFunc(history, func(e core.StoredEvent) bool { return e.Position > t.UpTo })
	turns, err := renderTurns(history, events.TurnID{}, after)
	if err != nil {
		return Transcript{}, err
	}
	if start != "" && len(turns) > 0 {
		start += "\n"
	}
	write := func(kept []*checkpointTurn) {
		var text strings.Builder
		text.WriteString(start)
		renderKept(&text, kept, len(turns)-len(kept))
		t.Text = text.String()
	}
	write(turns)
	if t.Text == "" {
		return Transcript{}, ErrNoHistory{session}
	}
	if !options.Fit || len(t.Text) < events.MaxReplacementBytes {
		return t, nil
	}
	kept, shortened := shorten(turns, events.MaxReplacementBytes-fitMargin-len(start))
	write(kept)
	if t.Shortened = shortened; len(t.Text) >= events.MaxReplacementBytes {
		return Transcript{}, ErrCannotFit{session}
	}
	return t, nil
}
