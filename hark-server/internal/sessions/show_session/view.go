package show_session

import (
	"context"
	"math"
	"slices"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

type Session struct {
	SessionID       events.SessionID     `json:"sessionId"`
	Title           *events.SessionTitle `json:"title"`
	Runtime         events.RuntimeName   `json:"runtime"`
	Model           events.ModelName     `json:"model"`
	Effort          events.Effort        `json:"effort"`
	Cwd             events.Dir           `json:"cwd"`
	SystemPrompt    events.SystemPrompt  `json:"systemPrompt"`
	SpawnedBy       events.Spawner       `json:"spawnedBy"`
	ForkedFrom      events.ForkPoint     `json:"forkedFrom"`
	Status          sessions.Status      `json:"status"`
	Archived        bool                 `json:"archived"`
	CreatedAt       string               `json:"createdAt"`
	LastTurnEndedAt string               `json:"lastTurnEndedAt"`
	Pending         []Pending            `json:"pending"`
	// RuntimeSession comes from the whole history: until its first turn, a fork's is the original's.
	RuntimeSession sessions.RuntimeSession `json:"runtimeSession"`
	Context        sessions.ContextSize    `json:"context"`
	Totals         Totals                  `json:"totals"`
}

// Totals sum the session's model calls and turns. Usage comes from the completed calls, not turn-ended, whose usage is
// zero after a crash; cost is the sum of each turn's share of the runtime's running total. Making a
// replacement of the context, such as a compacted copy, is no turn, so its usage and cost are added when known.
type Totals struct {
	Turns        int          `json:"turns"`
	Usage        events.Usage `json:"usage"`
	CacheHitRate float64      `json:"cacheHitRate"`
	CostUSD      float64      `json:"costUsd"`
}

type Pending struct {
	MessageID  events.MessageID   `json:"messageId"`
	From       events.Sender      `json:"from"`
	Text       events.MessageText `json:"text"`
	ReceivedAt string             `json:"receivedAt"`
}

func Show(ctx context.Context, store *core.EventStore, id events.SessionID) (Session, error) {
	history, err := sessions.HistoryOf(ctx, store, id)
	if err != nil {
		return Session{}, err
	}
	// Until its first turn ends, a fork's context is as full as the original's was.
	var inherited sessions.ContextSize
	if err := history.Inherited().Load(ctx, store, sessions.ContextSizeOf(nil, &inherited)); err != nil {
		return Session{}, err
	}
	var binding sessions.Binding
	if err := history.Load(ctx, store, sessions.BindingOf(&binding)); err != nil {
		return Session{}, err
	}
	var session *Session
	err = core.Load(ctx, store, core.NewFact(&session, []core.Tag{id.Tag()},
		core.OnRecorded(func(_ *Session, e events.SessionCreated, recordedAt string) *Session {
			return &Session{
				SessionID:       e.SessionID,
				Runtime:         e.Runtime,
				Model:           e.Model,
				Effort:          e.Effort,
				Cwd:             e.Cwd,
				SystemPrompt:    e.SystemPrompt,
				SpawnedBy:       e.SpawnedBy,
				ForkedFrom:      e.ForkedFrom,
				CreatedAt:       recordedAt,
				LastTurnEndedAt: "none",
				Pending:         []Pending{},
				Context:         inherited,
				Totals:          Totals{Usage: events.NoUsage()},
			}
		}),
		core.On(func(s *Session, e events.SessionTitled) *Session {
			if s != nil {
				s.Title = &e.Title
			}
			return s
		}),
		core.OnRecorded(func(s *Session, e events.MessageReceived, recordedAt string) *Session {
			if s != nil {
				s.Pending = append(s.Pending, Pending{MessageID: e.MessageID, From: e.From, Text: e.Text, ReceivedAt: recordedAt})
			}
			return s
		}),
		core.On(func(s *Session, e events.TurnStarted) *Session {
			if s != nil {
				consumed := e.MessageIDs.IDs()
				s.Pending = slices.DeleteFunc(s.Pending, func(p Pending) bool { return slices.Contains(consumed, p.MessageID) })
				s.Status = s.Status.TurnStarted()
				s.Context = s.Context.TurnStarted(e)
			}
			return s
		}),
		core.OnRecorded(func(s *Session, e events.TurnEnded, recordedAt string) *Session {
			if s != nil {
				s.Status = s.Status.TurnEnded()
				s.Context = s.Context.TurnEnded(e)
				s.LastTurnEndedAt = recordedAt
				s.Totals.Turns++
				s.Totals.CostUSD = math.Round((s.Totals.CostUSD+e.CostUSD.Float())*1e10) / 1e10
			}
			return s
		}),
		core.On(func(s *Session, e events.AssistantMessageCompleted) *Session {
			if s != nil {
				s.Totals.Usage = s.Totals.Usage.Plus(e.Usage)
				s.Totals.CacheHitRate = cacheHitRate(s.Totals.Usage)
			}
			return s
		}),
		core.On(func(s *Session, e events.ContextWindowReported) *Session {
			if s != nil {
				s.Context = s.Context.WindowReported(e)
			}
			return s
		}),
		core.On(func(s *Session, e events.RuntimeSessionBound) *Session {
			if s != nil {
				s.Context = s.Context.Bound(e)
			}
			return s
		}),
		core.On(func(s *Session, e events.ContextReplaced) *Session {
			if s != nil {
				s.Context = s.Context.Replaced(e)
				if usage, known := e.Usage.Value(); known {
					s.Totals = s.Totals.plus(usage, events.CostUSD{})
				}
				if cost, known := e.CostUSD.Value(); known {
					s.Totals = s.Totals.plus(events.NoUsage(), cost)
				}
			}
			return s
		}),
		core.On(func(s *Session, _ events.SessionKilled) *Session {
			if s != nil {
				s.Status = s.Status.Killed()
			}
			return s
		}),
		core.On(func(s *Session, _ events.SessionArchived) *Session {
			if s != nil {
				s.Status = s.Status.Archived()
			}
			return s
		}),
		core.On(func(s *Session, _ events.SessionUnarchived) *Session {
			if s != nil {
				s.Status = s.Status.Unarchived()
			}
			return s
		}),
	))
	if err != nil {
		return Session{}, err
	}
	if session == nil {
		return Session{}, sessions.ErrNotFound{SessionID: id}
	}
	session.Archived = session.Status.IsArchived()
	session.RuntimeSession = binding.RuntimeSession()
	return *session, nil
}

// plus adds what something other than a turn used and cost.
func (t Totals) plus(usage events.Usage, cost events.CostUSD) Totals {
	t.Usage = t.Usage.Plus(usage)
	t.CacheHitRate = cacheHitRate(t.Usage)
	t.CostUSD = math.Round((t.CostUSD+cost.Float())*1e10) / 1e10
	return t
}

func cacheHitRate(u events.Usage) float64 {
	read := u.CacheReadTokens.Int()
	all := u.InputTokens.Int() + read + u.CacheCreationTokens.Int()
	if all == 0 {
		return 0
	}
	return math.Round(float64(read)/float64(all)*1e4) / 1e4
}
