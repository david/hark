package send_message

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

var ErrMessageExists = errors.New("the message already exists")

// ErrImageNumberUsed refuses an [image n] tag that already names an image in the session, so a tag names one picture
// for the whole conversation.
type ErrImageNumberUsed struct {
	Numbers []int
	Next    int
}

func (e ErrImageNumberUsed) Error() string {
	var tags []string
	for _, n := range e.Numbers {
		tags = append(tags, fmt.Sprintf("[image %d]", n))
	}
	return fmt.Sprintf("%s already used in this session; the next free image number is %d", strings.Join(tags, ", "), e.Next)
}

type session struct {
	exists, killed, archived bool
}

type facts struct {
	session       session
	messageExists bool
	images        []int
}

func sessionState(id events.SessionID, state *session) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(s session, _ events.SessionCreated) session { s.exists = true; return s }),
		core.On(func(s session, _ events.SessionKilled) session { s.killed = true; return s }),
		core.On(func(s session, _ events.SessionArchived) session { s.archived = true; return s }),
		core.On(func(s session, _ events.SessionUnarchived) session { s.archived = false; return s }),
	)
}

func messageExists(id events.MessageID, exists *bool) core.Fact {
	return core.NewFact(exists, []core.Tag{id.Tag()},
		core.On(func(bool, events.MessageReceived) bool { return true }),
	)
}

// imagesUsed is every image number the session's messages have used.
func imagesUsed(id events.SessionID, numbers *[]int) core.Fact {
	return core.NewFact(numbers, []core.Tag{id.Tag()},
		core.On(func(numbers []int, e events.MessageReceived) []int {
			for _, image := range e.Images.Images() {
				numbers = append(numbers, image.Number.Int())
			}
			return numbers
		}),
	)
}

func nextImage(used []int) int {
	if len(used) == 0 {
		return 1
	}
	return slices.Max(used) + 1
}

func Decide(actor core.Actor, command Command, facts facts) ([]core.Event, error) {
	state := facts.session
	if !state.exists {
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	}
	if facts.messageExists {
		return nil, ErrMessageExists
	}
	if state.killed {
		return nil, sessions.ErrKilled{SessionID: command.sessionID}
	}
	if state.archived {
		return nil, sessions.ErrArchived{SessionID: command.sessionID}
	}
	var taken []int
	for _, image := range command.images.Images() {
		if slices.Contains(facts.images, image.Number.Int()) {
			taken = append(taken, image.Number.Int())
		}
	}
	if len(taken) > 0 {
		return nil, ErrImageNumberUsed{Numbers: taken, Next: nextImage(facts.images)}
	}
	from, err := events.SenderOf(actor)
	if err != nil {
		return nil, err
	}
	return []core.Event{events.MessageReceived{
		SessionID: command.sessionID,
		MessageID: command.messageID,
		From:      from,
		Text:      command.text,
		Images:    command.images,
	}}, nil
}
