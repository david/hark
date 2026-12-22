package observe_rate_limit

import (
	"context"
	"errors"
	"time"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

type Command struct {
	observed events.RateLimitObserved
}

// Parse takes the runtime's report: resetsAt in epoch seconds and utilization, each nil when not given.
func Parse(sessionID events.SessionID, status, limitType string, resetsAt *int64, utilization *float64) (Command, error) {
	observed := events.RateLimitObserved{SessionID: sessionID, ResetsAt: events.NoResetTime(), Utilization: events.NoUtilization()}
	var errs [3]error
	observed.Status, errs[0] = events.ParseRateLimitStatus(status)
	if limitType == "" {
		limitType = "none"
	}
	observed.LimitType, errs[1] = events.ParseLimitType(limitType)
	if resetsAt != nil {
		observed.ResetsAt = events.NewResetTime(time.Unix(*resetsAt, 0))
	}
	if utilization != nil {
		observed.Utilization, errs[2] = events.NewUtilization(*utilization)
	}
	if err := errors.Join(errs[:]...); err != nil {
		return Command{}, err
	}
	return Command{observed}, nil
}

func Decide(_ core.Actor, command Command, killed bool) ([]core.Event, error) {
	if killed {
		return nil, sessions.ErrKilled{SessionID: command.observed.SessionID}
	}
	return []core.Event{command.observed}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var killed bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, killed) },
		core.NewFact(&killed, []core.Tag{command.observed.SessionID.Tag()},
			core.On(func(bool, events.SessionKilled) bool { return true }),
		),
	)
}
