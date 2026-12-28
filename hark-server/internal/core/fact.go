package core

import "slices"

type Fact struct {
	query QueryItem
	load  func([]StoredEvent) error
}

type Change[V any] struct {
	eventType string
	apply     func(V, StoredEvent) (V, error)
}

func NewFact[V any](value *V, tags []Tag, changes ...Change[V]) Fact {
	query := QueryItem{Tags: tagStrings(tags)}
	for _, change := range changes {
		query.Types = append(query.Types, change.eventType)
	}
	load := func(events []StoredEvent) (err error) {
		var empty V
		*value = empty
		for _, event := range events {
			for _, change := range changes {
				if change.eventType != event.Type || !containsAll(event.Tags, query.Tags) {
					continue
				}
				if *value, err = change.apply(*value, event); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return Fact{query: query, load: load}
}

// Types are the event types the facts change on.
func Types(facts ...Fact) []string {
	var types []string
	for _, fact := range facts {
		types = append(types, fact.query.Types...)
	}
	return types
}

// Fold loads the facts from events that were already read.
func Fold(events []StoredEvent, facts ...Fact) error {
	for _, fact := range facts {
		if err := fact.load(events); err != nil {
			return err
		}
	}
	return nil
}

func On[E Event, V any](change func(V, E) V) Change[V] {
	return onStored(func(value V, event E, _ StoredEvent) V { return change(value, event) })
}

func OnRecorded[E Event, V any](change func(value V, event E, recordedAt string) V) Change[V] {
	return onStored(func(value V, event E, stored StoredEvent) V { return change(value, event, stored.RecordedAt) })
}

func OnPosition[E Event, V any](change func(value V, event E, position int64) V) Change[V] {
	return onStored(func(value V, event E, stored StoredEvent) V { return change(value, event, stored.Position) })
}

func onStored[E Event, V any](change func(value V, event E, stored StoredEvent) V) Change[V] {
	var event E
	return Change[V]{
		eventType: event.Type(),
		apply: func(value V, stored StoredEvent) (V, error) {
			event, err := Decode[E](stored.Data)
			if err != nil {
				return value, err
			}
			return change(value, event, stored), nil
		},
	}
}

func containsAll(tags, wanted []string) bool {
	return !slices.ContainsFunc(wanted, func(tag string) bool { return !slices.Contains(tags, tag) })
}
