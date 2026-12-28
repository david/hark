package loop

import (
	"errors"
	"time"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

func (m *Manager) publishRateLimits(id events.SessionID, reported []protocol.RateLimitWindow) error {
	observed, err := rateLimitObserved(id, reported)
	if err != nil {
		return err
	}
	return m.cfg.Transients.Publish(core.SystemActor(), core.NoClient(), observed)
}

func rateLimitObserved(id events.SessionID, reported []protocol.RateLimitWindow) (events.RateLimitObserved, error) {
	var windows []events.RateLimitWindow
	for _, r := range reported {
		window := events.RateLimitWindow{Utilization: events.NoUtilization(), ResetsAt: events.NoResetTime()}
		var errs [2]error
		window.Name, errs[0] = events.ParseLimitName(r.Name)
		if r.Utilization != nil {
			window.Utilization, errs[1] = events.NewUtilization(*r.Utilization)
		}
		if r.ResetsAt != nil {
			window.ResetsAt = events.NewResetTime(time.Unix(*r.ResetsAt, 0))
		}
		if err := errors.Join(errs[:]...); err != nil {
			return events.RateLimitObserved{}, err
		}
		windows = append(windows, window)
	}
	list, err := events.NewRateLimitWindows(windows)
	return events.RateLimitObserved{SessionID: id, Windows: list}, err
}
