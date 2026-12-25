package end_turn

import (
	"context"
	"errors"
	"math"
	"time"

	"hark/core"
	"hark/events"
)

var ErrTurnNotStarted = errors.New("the turn has not started")

type Command struct {
	sessionID     events.SessionID
	turnID        events.TurnID
	reason        events.TurnEndReason
	errors        events.ErrorList
	stopReason    events.StopReason
	usage         events.Usage
	contextTokens events.Count
	runtimeCost   events.RuntimeCost
	turnCostUSD   *float64
	runtimeAPI    events.RuntimeDuration
	prompt        events.PromptReceipt
	now           time.Time
}

// Outcome's Received says that the runtime is known to have received the turn's messages. RuntimeCostUSD is the runtime
// session's running total; TurnCostUSD, what the turn itself cost, is used only where the total can't tell.
type Outcome struct {
	Reason               events.TurnEndReason
	Errors               []string
	StopReason           string
	Usage                events.Usage
	ContextTokens        int64
	RuntimeCostUSD       *float64
	TurnCostUSD          *float64
	RuntimeAPIDurationMs *int64
	Received             bool
}

func Parse(sessionID events.SessionID, turnID events.TurnID, outcome Outcome, now time.Time) (Command, error) {
	command := Command{
		sessionID:   sessionID,
		turnID:      turnID,
		reason:      outcome.Reason,
		usage:       outcome.Usage,
		runtimeCost: events.NoRuntimeCost(),
		turnCostUSD: outcome.TurnCostUSD,
		runtimeAPI:  events.NoRuntimeDuration(),
		prompt:      events.PromptUnconfirmed,
		now:         now,
	}
	if outcome.Received {
		command.prompt = events.PromptReceived
	}
	var errs [5]error
	command.errors, errs[0] = events.NewErrorList(outcome.Errors...)
	command.stopReason, errs[1] = events.ParseStopReason(outcome.StopReason)
	command.contextTokens, errs[2] = events.NewCount(outcome.ContextTokens)
	if outcome.RuntimeCostUSD != nil {
		command.runtimeCost, errs[3] = events.NewRuntimeCost(*outcome.RuntimeCostUSD)
	}
	if outcome.RuntimeAPIDurationMs != nil {
		command.runtimeAPI, errs[4] = events.NewRuntimeDuration(*outcome.RuntimeAPIDurationMs)
	}
	if err := errors.Join(errs[:]...); err != nil {
		return Command{}, err
	}
	return command, nil
}

type turn struct {
	started   bool
	startedAt string
	ended     bool
}

type totals struct {
	cost float64
	api  int64
	// costUnknown and apiUnknown are set on a copy, or a runtime session that was handed over, until its first total:
	// Claude Code doesn't say what a copy's totals start from, and they may include the original's. A compacted copy's
	// cost is known, from its compaction.
	costUnknown, apiUnknown bool
	forks                   map[events.RuntimeSessionID]events.Fork
}

func turnState(id events.TurnID, state *turn) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.OnRecorded(func(t turn, _ events.TurnStarted, recordedAt string) turn {
			t.started, t.startedAt = true, recordedAt
			return t
		}),
		core.On(func(t turn, _ events.TurnEnded) turn { t.ended = true; return t }),
	)
}

// sessionTotals starts again at each binding: a new runtime session reports its totals from zero, a compacted fork from
// what they were when its compaction was done, and any other copy, or one handed over, from an unknown amount.
func sessionTotals(id events.SessionID, state *totals) core.Fact {
	return core.NewFact(state, []core.Tag{id.Tag()},
		core.On(func(t totals, e events.SessionCompacted) totals {
			if fork, ok := e.Fork.Fork(); ok {
				if t.forks == nil {
					t.forks = map[events.RuntimeSessionID]events.Fork{}
				}
				t.forks[fork.RuntimeSessionID] = fork
			}
			return t
		}),
		core.On(func(t totals, e events.RuntimeSessionBound) totals {
			if _, copied := e.CopyOf.RuntimeSession(); copied || e.Start == events.StartedReplacement {
				return totals{costUnknown: true, apiUnknown: true, forks: t.forks}
			}
			fork, ok := t.forks[e.RuntimeSessionID]
			if !ok {
				return totals{forks: t.forks}
			}
			cost, _ := fork.RuntimeCostUSD.Value()
			return totals{cost: cost, apiUnknown: true, forks: t.forks}
		}),
		core.On(func(t totals, e events.TurnEnded) totals {
			if cost, ok := e.RuntimeCostUSD.Value(); ok {
				// A total of 0 on a copy may be a failed turn's, and says nothing of what the next one starts from.
				t.cost, t.costUnknown = cost, t.costUnknown && cost == 0
			}
			if api, ok := e.RuntimeAPIDurationMs.Value(); ok {
				t.api, t.apiUnknown = api, false
			}
			return t
		}),
	)
}

func Decide(_ core.Actor, command Command, state turn, base totals) ([]core.Event, error) {
	if !state.started {
		return nil, ErrTurnNotStarted
	}
	if state.ended {
		return nil, nil
	}
	started, err := time.Parse(time.RFC3339, state.startedAt)
	if err != nil {
		return nil, err
	}
	duration, err := events.NewCount(max(0, command.now.Sub(started).Milliseconds()))
	if err != nil {
		return nil, err
	}
	spent := costShare(command.runtimeCost, base.cost)
	if base.costUnknown {
		spent = 0
		if command.turnCostUSD != nil {
			spent = roundCost(*command.turnCostUSD)
		}
	}
	cost, err := events.NewCostUSD(spent)
	if err != nil {
		return nil, err
	}
	share := apiShare(command.runtimeAPI, base.api)
	if base.apiUnknown {
		share = min(share, duration.Int())
	}
	api, err := events.NewCount(share)
	if err != nil {
		return nil, err
	}
	return []core.Event{events.TurnEnded{
		SessionID:            command.sessionID,
		TurnID:               command.turnID,
		Reason:               command.reason,
		Errors:               command.errors,
		StopReason:           command.stopReason,
		Usage:                command.usage,
		ContextTokens:        command.contextTokens,
		RuntimeCostUSD:       command.runtimeCost,
		CostUSD:              cost,
		DurationMs:           duration,
		RuntimeAPIDurationMs: command.runtimeAPI,
		APIDurationMs:        api,
		Prompt:               command.prompt,
	}}, nil
}

// costShare is the growth of the running total since the base; a total that went down was reset, so it is all this turn's.
func costShare(total events.RuntimeCost, base float64) float64 {
	value, ok := total.Value()
	switch {
	case !ok:
		return 0
	case value < base:
		return value
	}
	return roundCost(value - base)
}

func roundCost(cost float64) float64 {
	return math.Round(cost*1e10) / 1e10
}

func apiShare(total events.RuntimeDuration, base int64) int64 {
	value, ok := total.Value()
	switch {
	case !ok:
		return 0
	case value < base:
		return value
	}
	return value - base
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var state turn
	var base totals
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, state, base) },
		turnState(command.turnID, &state),
		sessionTotals(command.sessionID, &base),
	)
}
