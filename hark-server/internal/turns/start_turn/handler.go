package start_turn

import (
	"errors"
	"slices"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var (
	ErrTurnOpen       = errors.New("the session is already in a turn")
	ErrNothingPending = errors.New("the session has no pending messages")
)

type session struct {
	exists   bool
	killed   bool
	archived bool
	openTurn bool
	turns    int
	pending  []events.MessageReceived
	latest   Turn
	lost     []Turn
	// received is whether the runtime received a turn, and with it all that were lost before.
	received bool
}

func sessionState(tags []core.Tag, state *session) core.Fact {
	return core.NewFact(state, tags,
		core.On(func(s session, _ events.SessionCreated) session { s.exists = true; return s }),
		core.On(func(s session, _ events.SessionKilled) session { s.killed = true; return s }),
		core.On(func(s session, _ events.SessionArchived) session { s.archived = true; return s }),
		core.On(func(s session, _ events.SessionUnarchived) session { s.archived = false; return s }),
		core.On(func(s session, e events.MessageReceived) session {
			s.pending = append(slices.Clip(s.pending), e)
			return s
		}),
		core.On(func(s session, e events.TurnStarted) session {
			consumed := e.MessageIDs.IDs()
			s.openTurn = true
			s.turns++
			s.latest = Turn{Number: s.turns}
			var pending []events.MessageReceived
			for _, m := range s.pending {
				if slices.Contains(consumed, m.MessageID) {
					s.latest.Messages = append(s.latest.Messages, m)
				} else {
					pending = append(pending, m)
				}
			}
			s.pending = pending
			return s
		}),
		core.On(func(s session, e events.TurnEnded) session {
			s.openTurn = false
			if e.Prompt != events.PromptUnconfirmed {
				s.lost, s.received = nil, true
				return s
			}
			s.latest.Reason = e.Reason
			s.lost = append(slices.Clip(s.lost), s.latest)
			return s
		}),
	)
}

// start is the session's next turn. A fork's turns go on from those it inherited, and until its runtime received one of
// its own, it is still to be told of the inherited ones that were lost.
func (s session) start(inherited session) Started {
	lost := slices.Clone(s.lost)
	for i := range lost {
		lost[i].Number += inherited.turns
	}
	if !s.received {
		lost = slices.Concat(inherited.lost, lost)
	}
	return Started{Number: inherited.turns + s.turns + 1, Messages: s.pending, Lost: lost}
}

func Decide(_ core.Actor, command Command, state session) ([]core.Event, error) {
	switch {
	case !state.exists:
		return nil, sessions.ErrNotFound{SessionID: command.sessionID}
	case state.killed:
		return nil, sessions.ErrKilled{SessionID: command.sessionID}
	case state.archived:
		return nil, sessions.ErrArchived{SessionID: command.sessionID}
	case state.openTurn:
		return nil, ErrTurnOpen
	case len(state.pending) == 0:
		return nil, ErrNothingPending
	}
	var ids []events.MessageID
	for _, message := range state.pending {
		ids = append(ids, message.MessageID)
	}
	list, err := events.NewMessageIDList(ids)
	if err != nil {
		return nil, err
	}
	return []core.Event{events.TurnStarted{SessionID: command.sessionID, TurnID: command.turnID, MessageIDs: list}}, nil
}
