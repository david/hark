package replace_context

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Command struct {
	replaced events.ContextReplaced
}

// ErrTooLong's Size says what is how long.
type ErrTooLong struct {
	Size string
}

func (e ErrTooLong) Error() string {
	return fmt.Sprintf("%s; the text to replace the context with may be at most %d (300 KB), so shorten it; hark session history --fit does that to what it prints", e.Size, events.MaxReplacementBytes)
}

var ErrTwoReplacements = errors.New("a context is replaced with a text or with a runtime session, not with both")

// Parse takes the text or the ID of the runtime session to replace the context with; the other one is empty.
func Parse(sessionID events.SessionID, upTo int64, text, runtimeSession string, usage events.ReplacementUsage, cost events.ReplacementCost) (Command, error) {
	if text != "" && runtimeSession != "" {
		return Command{}, ErrTwoReplacements
	}
	if len(text) > events.MaxReplacementBytes {
		return Command{}, ErrTooLong{fmt.Sprintf("the text is %d bytes", len(text))}
	}
	replaced := events.ContextReplaced{SessionID: sessionID, Usage: usage, CostUSD: cost}
	var errs [2]error
	replaced.UpTo, errs[0] = events.NewLogPosition(upTo)
	if runtimeSession != "" {
		id, err := events.ParseRuntimeSessionID(runtimeSession)
		replaced.Content, errs[1] = events.ReplacedWithRuntimeSession(id), err
	} else {
		parsed, err := events.ParseReplacementText(text)
		replaced.Content, errs[1] = events.ReplacedWithText(parsed), err
	}
	return Command{replaced}, errors.Join(errs[:]...)
}

// ErrPastEnd is refused, as turns still to come would be left out unseen.
type ErrPastEnd struct {
	UpTo int64
}

func (e ErrPastEnd) Error() string {
	return fmt.Sprintf("position %d is past the end of the log; hark session history prints a usable one", e.UpTo)
}

type ErrInTurn struct {
	UpTo, Nearest int64
}

func (e ErrInTurn) Error() string {
	return fmt.Sprintf("position %d is in the middle of a turn; the nearest usable one is %d", e.UpTo, e.Nearest)
}

// ErrUnreceived is refused, as the messages of a turn that the model may never have received are told to it again only
// when they aren't covered.
type ErrUnreceived struct {
	UpTo, Nearest int64
}

func (e ErrUnreceived) Error() string {
	return fmt.Sprintf("position %d is past messages that the model may not have received by then; the nearest usable one is %d", e.UpTo, e.Nearest)
}

type ErrReplacedFurther struct {
	SessionID events.SessionID
	UpTo      int64
}

func (e ErrReplacedFurther) Error() string {
	return fmt.Sprintf("the context of session %s is already replaced up to position %d; use that position or a later one", e.SessionID, e.UpTo)
}

// ErrRuntimeSessionUsed is refused, as the next turn would write into a runtime session that is another conversation's.
type ErrRuntimeSessionUsed struct {
	RuntimeSessionID events.RuntimeSessionID
	SessionID        events.SessionID
}

func (e ErrRuntimeSessionUsed) Error() string {
	return fmt.Sprintf("runtime session %s is already used by session %s; hand over a copy that nothing else uses", e.RuntimeSessionID, e.SessionID)
}

// usedBy finds the session that ran on a runtime session, or was given it, if any.
func usedBy(id events.RuntimeSessionID, value **events.SessionID) core.Fact {
	return core.NewFact(value, nil,
		core.On(func(user *events.SessionID, e events.RuntimeSessionBound) *events.SessionID {
			if e.RuntimeSessionID == id {
				return &e.SessionID
			}
			return user
		}),
		core.On(func(user *events.SessionID, e events.ContextReplaced) *events.SessionID {
			if given, ok := e.Content.RuntimeSession(); ok && given == id {
				return &e.SessionID
			}
			return user
		}),
	)
}

type state struct {
	killed     bool
	turns      []turn
	replacedTo int64
}

// turn is the positions of a turn's start and end, which is 0 while it runs.
type turn struct {
	start, end int64
	received   bool
}

// span is where a replacement may not end: in a turn, or between one that the runtime may not have received and the end
// of the next one that it did, which gave it the messages again. Its end is 0 while there is none.
type span struct {
	start, end int64
	lost       bool
}

func spansOf(turns []turn) []span {
	var spans []span
	for _, t := range turns {
		if len(spans) == 0 || spans[len(spans)-1].end > 0 {
			spans = append(spans, span{start: t.start})
		}
		last := &spans[len(spans)-1]
		if t.received {
			last.end = t.end
		} else if t.end > 0 {
			last.lost = true
		}
	}
	return spans
}

func stateOf(tags []core.Tag, value *state) core.Fact {
	return core.NewFact(value, tags,
		core.On(func(s state, _ events.SessionKilled) state { s.killed = true; return s }),
		core.OnPosition(func(s state, _ events.TurnStarted, position int64) state {
			s.turns = append(s.turns, turn{start: position})
			return s
		}),
		core.OnPosition(func(s state, e events.TurnEnded, position int64) state {
			last := &s.turns[len(s.turns)-1]
			last.end, last.received = position, e.Prompt != events.PromptUnconfirmed
			return s
		}),
		core.On(func(s state, e events.ContextReplaced) state { s.replacedTo = e.UpTo.Int(); return s }),
	)
}

// Decide takes the same position again, so that the latest replacement wins, and an archived session, whose replacement
// waits until it is unarchived. inherited is what a fork's history has from before the fork, and user the session that
// uses the runtime session handed over.
func Decide(_ core.Actor, command Command, inherited, own state, user *events.SessionID) ([]core.Event, error) {
	id, upTo := command.replaced.SessionID, command.replaced.UpTo.Int()
	if own.killed {
		return nil, sessions.ErrKilled{SessionID: id}
	}
	if replaced := max(inherited.replacedTo, own.replacedTo); upTo < replaced {
		return nil, ErrReplacedFurther{id, replaced}
	}
	for _, s := range spansOf(slices.Concat(inherited.turns, own.turns)) {
		if upTo < s.start || s.end > 0 && upTo >= s.end {
			continue
		}
		nearest := s.start - 1
		if s.end > 0 && s.end-upTo < upTo-nearest {
			nearest = s.end
		}
		if s.lost {
			return nil, ErrUnreceived{upTo, nearest}
		}
		return nil, ErrInTurn{upTo, nearest}
	}
	if runtimeSession, ok := command.replaced.Content.RuntimeSession(); ok && user != nil {
		return nil, ErrRuntimeSessionUsed{runtimeSession, *user}
	}
	return []core.Event{command.replaced}, nil
}

// Handle returns the position of the event it recorded.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) (int64, error) {
	id, upTo := command.replaced.SessionID, command.replaced.UpTo.Int()
	history, err := sessions.HistoryOf(ctx, store, id)
	if err != nil {
		return 0, err
	}
	var inherited, own state
	if err := history.Inherited().Load(ctx, store, stateOf(nil, &inherited)); err != nil {
		return 0, err
	}
	reached, _, err := store.Read(ctx, core.Query{{}}, upTo-1, 1)
	if err != nil {
		return 0, err
	}
	if len(reached) == 0 {
		return 0, ErrPastEnd{upTo}
	}
	var user *events.SessionID
	facts := []core.Fact{stateOf([]core.Tag{id.Tag()}, &own)}
	if runtimeSession, ok := command.replaced.Content.RuntimeSession(); ok {
		facts = append(facts, usedBy(runtimeSession, &user))
	}
	for {
		position, err := core.ExecuteAt(ctx, store, actor, client,
			func() ([]core.Event, error) { return Decide(actor, command, inherited, own, user) },
			facts...,
		)
		if !errors.Is(err, core.ErrConflict) {
			return position, err
		}
	}
}
