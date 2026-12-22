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

// Decide records the end of the compaction that is running. With none running it records nothing.
func Decide(_ core.Actor, command Command, running bool) ([]core.Event, error) {
	switch {
	case !running:
		return nil, nil
	case command.failed != nil:
		return []core.Event{*command.failed}, nil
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
	var running bool
	return core.Execute(ctx, store, actor, client,
		func() ([]core.Event, error) { return Decide(actor, command, running) },
		core.NewFact(&running, []core.Tag{command.sessionID.Tag()},
			core.On(func(bool, events.CompactionStarted) bool { return true }),
			core.On(func(bool, events.CompactionFailed) bool { return false }),
			core.On(func(running bool, e events.SessionCompacted) bool {
				_, forked := e.Fork.Fork()
				return running && !forked
			}),
		),
	)
}
