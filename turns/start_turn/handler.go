package start_turn

import (
	"errors"
	"slices"

	"hark/core"
	"hark/events"
	"hark/sessions"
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
}

func sessionState(id events.SessionID, state *session) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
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
				s.lost = nil
				return s
			}
			s.latest.Reason = e.Reason
			s.lost = append(slices.Clip(s.lost), s.latest)
			return s
		}),
	)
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
