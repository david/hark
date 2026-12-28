package send_message

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var ErrMessageExists = errors.New("the message already exists")

// ErrNotTheUser keeps a session from hiding behind a schedule: only what comes from outside every session may be one.
var ErrNotTheUser = errors.New("a session can't send as a schedule")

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
	// inherited is the image numbers a fork's history used before the fork.
	inherited []int
}

func (f facts) usedImages() []int {
	return slices.Concat(f.inherited, f.images)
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

// imagesUsed is every image number that messages with the tags have used.
func imagesUsed(tags []core.Tag, numbers *[]int) core.Fact {
	return core.NewFact(numbers, tags,
		core.On(func(numbers []int, e events.MessageReceived) []int {
			for _, image := range e.Images.Images() {
				numbers = append(numbers, image.Number.Int())
			}
			return numbers
		}),
	)
}

// inheritedImages never changes, so it is read apart from what the append depends on.
func inheritedImages(ctx context.Context, store *core.EventStore, id events.SessionID) ([]int, error) {
	history, err := sessions.HistoryOf(ctx, store, id)
	if err != nil {
		return nil, err
	}
	var numbers []int
	err = history.Inherited().Load(ctx, store, imagesUsed(nil, &numbers))
	return numbers, err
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
	used := facts.usedImages()
	for _, image := range command.images.Images() {
		if slices.Contains(used, image.Number.Int()) {
			taken = append(taken, image.Number.Int())
		}
	}
	if len(taken) > 0 {
		return nil, ErrImageNumberUsed{Numbers: taken, Next: nextImage(used)}
	}
	from, err := events.SenderOf(actor)
	if err != nil {
		return nil, err
	}
	if command.schedule.IsSchedule() {
		if actor != core.UserActor() {
			return nil, ErrNotTheUser
		}
		from = command.schedule
	}
	return []core.Event{events.MessageReceived{
		SessionID: command.sessionID,
		MessageID: command.messageID,
		From:      from,
		Text:      command.text,
		Images:    command.images,
	}}, nil
}
