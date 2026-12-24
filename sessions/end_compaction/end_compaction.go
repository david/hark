package end_compaction

import (
	"context"
	"errors"

	"hark/core"
	"hark/events"
)

// Outcome is a compacted fork, or the error that kept it from being made.
type Outcome struct {
	RuntimeSessionID string
	Trigger          string
	PreTokens        int64
	Usage            events.Usage
	CostUSD          float64
	RuntimeCostUSD   *float64
	Error            string
}

const replacedMeanwhile = "the session's context was replaced during the compaction"

// compaction is whether one is running, and whether the context it started from was replaced since.
type compaction struct {
	running, replaced bool
}

type Command struct {
	sessionID events.SessionID
	failed    *events.CompactionFailed
	trigger   events.CompactionTrigger
	preTokens events.Count
	fork      events.Fork
}

func Parse(sessionID events.SessionID, outcome Outcome) (Command, error) {
	command := Command{sessionID: sessionID}
	if outcome.Error != "" {
		reason, err := events.ParseCompactionError(outcome.Error)
		command.failed = &events.CompactionFailed{SessionID: sessionID, Error: reason}
		return command, err
	}
	command.fork.Usage, command.fork.RuntimeCostUSD = outcome.Usage, events.NoRuntimeCost()
	var errs [5]error
	command.fork.RuntimeSessionID, errs[0] = events.ParseRuntimeSessionID(outcome.RuntimeSessionID)
	command.trigger, errs[1] = events.ParseCompactionTrigger(outcome.Trigger)
	command.preTokens, errs[2] = events.NewCount(outcome.PreTokens)
	command.fork.CostUSD, errs[3] = events.NewCostUSD(outcome.CostUSD)
	if outcome.RuntimeCostUSD != nil {
		command.fork.RuntimeCostUSD, errs[4] = events.NewRuntimeCost(*outcome.RuntimeCostUSD)
	}
	return command, errors.Join(errs[:]...)
}

// Decide records the end of the compaction that is running. With none running it records nothing. One of a context that
// was replaced meanwhile fails, as it would take the replacement's place.
func Decide(_ core.Actor, command Command, state compaction) ([]core.Event, error) {
	switch {
	case !state.running:
		return nil, nil
	case command.failed != nil:
		return []core.Event{*command.failed}, nil
	case state.replaced:
		reason, err := events.ParseCompactionError(replacedMeanwhile)
		return []core.Event{events.CompactionFailed{SessionID: command.sessionID, Error: reason}}, err
	}
	return []core.Event{events.SessionCompacted{
		SessionID: command.sessionID,
		TurnID:    events.NoCompactionTurn(),
		Trigger:   command.trigger,
		PreTokens: command.preTokens,
		Fork:      events.CompactedInFork(command.fork),
	}}, nil
}

func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var state compaction
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, state) },
		core.NewFact(&state, []core.Tag{command.sessionID.Tag()},
			core.On(func(compaction, events.CompactionStarted) compaction { return compaction{running: true} }),
			core.On(func(compaction, events.CompactionFailed) compaction { return compaction{} }),
			core.On(func(c compaction, e events.SessionCompacted) compaction {
				_, forked := e.Fork.Fork()
				c.running = c.running && !forked
				return c
			}),
			core.On(func(c compaction, _ events.ContextReplaced) compaction { c.replaced = true; return c }),
		),
	)
}
