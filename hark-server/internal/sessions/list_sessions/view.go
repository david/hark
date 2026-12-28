package list_sessions

import (
	"context"
	"slices"
	"strings"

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
	SpawnedBy       events.Spawner       `json:"spawnedBy"`
	ForkedFrom      events.ForkPoint     `json:"forkedFrom"`
	Status          sessions.Status      `json:"status"`
	Archived        bool                 `json:"archived"`
	CreatedAt       string               `json:"createdAt"`
	LastTurnEndedAt string               `json:"lastTurnEndedAt"`
	Waiting         int                  `json:"waiting"`
	Context         sessions.ContextSize `json:"context"`
	Position        int64                `json:"position"`
}

type Filter int

const (
	Unarchived Filter = iota
	OnlyArchived
	All
)

type Query struct {
	Filter    Filter
	Children  bool
	SpawnedBy *events.SessionID
	Cwd       *events.Dir
}

// List lists the sessions q keeps. Child sessions are left out unless q.Children is set or q.SpawnedBy names their spawner.
func List(ctx context.Context, store *core.EventStore, q Query) ([]Session, error) {
	list := []Session{}
	at := func(list []Session, id events.SessionID, change func(*Session)) []Session {
		for i := range list {
			if list[i].SessionID == id {
				change(&list[i])
			}
		}
		return list
	}
	status := func(list []Session, id events.SessionID, change func(sessions.Status) sessions.Status) []Session {
		return at(list, id, func(s *Session) { s.Status = change(s.Status) })
	}
	position, err := core.LoadAt(ctx, store, core.NewFact(&list, nil,
		core.OnRecorded(func(list []Session, e events.SessionCreated, recordedAt string) []Session {
			var inherited sessions.ContextSize
			if original, forked := e.ForkedFrom.Session(); forked {
				at(list, original, func(s *Session) { inherited = s.Context })
			}
			return append(list, Session{
				Context:         inherited,
				SessionID:       e.SessionID,
				Runtime:         e.Runtime,
				Model:           e.Model,
				Effort:          e.Effort,
				Cwd:             e.Cwd,
				SpawnedBy:       e.SpawnedBy,
				ForkedFrom:      e.ForkedFrom,
				CreatedAt:       recordedAt,
				LastTurnEndedAt: "none",
			})
		}),
		core.On(func(list []Session, e events.SessionTitled) []Session {
			for i := range list {
				if list[i].SessionID == e.SessionID {
					list[i].Title = &e.Title
				}
			}
			return list
		}),
		core.On(func(list []Session, e events.MessageReceived) []Session {
			return at(list, e.SessionID, func(s *Session) { s.Waiting++ })
		}),
		core.On(func(list []Session, e events.TurnStarted) []Session {
			list = at(list, e.SessionID, func(s *Session) {
				s.Waiting -= len(e.MessageIDs.IDs())
				s.Context = s.Context.TurnStarted(e)
			})
			return status(list, e.SessionID, sessions.Status.TurnStarted)
		}),
		core.OnRecorded(func(list []Session, e events.TurnEnded, recordedAt string) []Session {
			list = at(list, e.SessionID, func(s *Session) {
				s.Context = s.Context.TurnEnded(e)
				s.LastTurnEndedAt = recordedAt
			})
			return status(list, e.SessionID, sessions.Status.TurnEnded)
		}),
		core.On(func(list []Session, e events.ContextWindowReported) []Session {
			return at(list, e.SessionID, func(s *Session) { s.Context = s.Context.WindowReported(e) })
		}),
		core.On(func(list []Session, e events.RuntimeSessionBound) []Session {
			return at(list, e.SessionID, func(s *Session) { s.Context = s.Context.Bound(e) })
		}),
		core.On(func(list []Session, e events.ContextReplaced) []Session {
			return at(list, e.SessionID, func(s *Session) { s.Context = s.Context.Replaced(e) })
		}),
		core.On(func(list []Session, e events.SessionKilled) []Session {
			return status(list, e.SessionID, sessions.Status.Killed)
		}),
		core.On(func(list []Session, e events.SessionArchived) []Session {
			return status(list, e.SessionID, sessions.Status.Archived)
		}),
		core.On(func(list []Session, e events.SessionUnarchived) []Session {
			return status(list, e.SessionID, sessions.Status.Unarchived)
		}),
	))
	for i := range list {
		list[i].Archived = list[i].Status.IsArchived()
		list[i].Position = position
	}
	list = slices.DeleteFunc(list, func(s Session) bool {
		return q.Filter == Unarchived && s.Archived || q.Filter == OnlyArchived && !s.Archived
	})
	if q.SpawnedBy != nil {
		list = slices.DeleteFunc(list, func(s Session) bool {
			spawner, ok := s.SpawnedBy.Session()
			return !ok || spawner != *q.SpawnedBy
		})
	} else if !q.Children {
		list = slices.DeleteFunc(list, func(s Session) bool {
			_, child := s.SpawnedBy.Session()
			return child
		})
	}
	if q.Cwd != nil {
		root := q.Cwd.String()
		list = slices.DeleteFunc(list, func(s Session) bool {
			cwd := s.Cwd.String()
			return cwd != root && !strings.HasPrefix(cwd, strings.TrimSuffix(root, "/")+"/")
		})
	}
	if list == nil {
		list = []Session{}
	}
	return list, err
}
