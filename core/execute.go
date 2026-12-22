package core

import "context"

type metadata struct {
	Actor  Actor       `json:"actor"`
	Client ClientLabel `json:"client"`
}

func Execute(ctx context.Context, store *EventStore, actor Actor, client ClientLabel, decide func() ([]Event, error), facts ...Fact) error {
	_, err := execute(ctx, store, actor, client, nil, decide, facts...)
	return err
}

// ExecuteWithImages is Execute for a command that brings images: they are appended with the decided events, in one
// transaction, so an event never refers to an image that isn't stored.
func ExecuteWithImages(ctx context.Context, store *EventStore, actor Actor, client ClientLabel, images []Image, decide func() ([]Event, error), facts ...Fact) error {
	_, err := execute(ctx, store, actor, client, images, decide, facts...)
	return err
}

// ExecuteAt is Execute that also returns the position of the last event it appended.
func ExecuteAt(ctx context.Context, store *EventStore, actor Actor, client ClientLabel, decide func() ([]Event, error), facts ...Fact) (int64, error) {
	return execute(ctx, store, actor, client, nil, decide, facts...)
}

func execute(ctx context.Context, store *EventStore, actor Actor, client ClientLabel, images []Image, decide func() ([]Event, error), facts ...Fact) (int64, error) {
	query, last, err := load(ctx, store, facts)
	if err != nil {
		return 0, err
	}
	events, err := decide()
	if err != nil {
		return 0, err
	}
	stored, err := toStored(events, metadata{Actor: actor, Client: client})
	if err != nil {
		return 0, err
	}
	return store.Append(ctx, stored, Condition{Query: query, After: last}, images...)
}

func Load(ctx context.Context, store *EventStore, facts ...Fact) error {
	_, _, err := load(ctx, store, facts)
	return err
}

// LoadAt loads the facts and returns the position of the last event they read: every later event that changes them
// comes after it.
func LoadAt(ctx context.Context, store *EventStore, facts ...Fact) (int64, error) {
	_, last, err := load(ctx, store, facts)
	return last, err
}

func load(ctx context.Context, store *EventStore, facts []Fact) (Query, int64, error) {
	var query Query
	for _, fact := range facts {
		query = append(query, fact.query)
	}
	history, last, err := store.Read(ctx, query, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	for _, fact := range facts {
		if err := fact.load(history); err != nil {
			return nil, 0, err
		}
	}
	return query, last, nil
}

func toStored(events []Event, meta metadata) ([]StoredEvent, error) {
	metadataJSON, err := Encode(meta)
	if err != nil {
		return nil, err
	}
	var stored []StoredEvent
	for _, event := range events {
		data, err := Encode(event)
		if err != nil {
			return nil, err
		}
		stored = append(stored, StoredEvent{
			Type:     event.Type(),
			Tags:     tagStrings(event.Tags()),
			Data:     data,
			Metadata: metadataJSON,
		})
	}
	return stored, nil
}
