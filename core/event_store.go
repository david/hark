package core

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrConflict = errors.New("a matching event was appended after the read")

// StorageError is the database failing, as on a full disk: the same read or append may succeed later.
type StorageError struct{ err error }

func (e StorageError) Error() string { return e.err.Error() }

func (e StorageError) Unwrap() error { return e.err }

func storage(err error) error {
	if err == nil {
		return nil
	}
	return StorageError{err}
}

// StoredEvent is an event as the log holds it, or a transient one, which has no position.
type StoredEvent struct {
	Position   int64
	Type       string
	Tags       []string
	Data       []byte
	Metadata   []byte
	RecordedAt string
}

func recordedAt(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

type Query []QueryItem

// QueryItem's Until is the last position it matches, or 0 for no end. It is for reading: a condition that ends would
// miss what was appended after it.
type QueryItem struct {
	Types []string
	Tags  []string
	Until int64
}

type Condition struct {
	Query Query
	After int64
}

type EventStore struct {
	db     *sql.DB
	now    func() time.Time
	notify *Notifier
	also   func(context.Context, *Queries) error
}

func NewEventStore(db *sql.DB, now func() time.Time) *EventStore {
	return &EventStore{db: db, now: now, notify: NewNotifier()}
}

// With is a store that calls also in the transaction of each append, so that what it writes is there exactly when the
// events are.
func (s *EventStore) With(also func(context.Context, *Queries) error) *EventStore {
	with := *s
	with.also = also
	return &with
}

// Do writes what isn't an event, in one transaction.
func (s *EventStore) Do(ctx context.Context, write func(context.Context, *Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storage(err)
	}
	defer tx.Rollback()
	if err := write(ctx, New(tx)); err != nil {
		return storage(err)
	}
	return storage(tx.Commit())
}

// Queries reads what isn't an event.
func (s *EventStore) Queries() *Queries { return New(s.db) }

// Changed is correct only while this process is the database's only writer; hark server run refuses a live socket for that.
func (s *EventStore) Changed() <-chan struct{} {
	return s.notify.Wait()
}

func (s *EventStore) Read(ctx context.Context, query Query, after int64, limit int) ([]StoredEvent, int64, error) {
	events, err := read(ctx, s.db, query, after, limit)
	if err != nil || len(events) == 0 {
		return nil, after, err
	}
	return events, events[len(events)-1].Position, nil
}

// Image is a picture that events refer to by ID. Its bytes stay out of the events, so loading a history or printing
// events never carries them, and it is stored in the same transaction as the events that refer to it.
type Image struct {
	ID        string
	MediaType string
	Data      []byte
}

var ErrImageNotFound = errors.New("no such image")

// Append stores the events and the images they refer to, all or nothing, and returns the position of the last event
// it appended. An image already stored is kept as it is.
func (s *EventStore) Append(ctx context.Context, events []StoredEvent, condition Condition, images ...Image) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, storage(err)
	}
	defer tx.Rollback()
	conflicting, err := read(ctx, tx, condition.Query, condition.After, 1)
	if err != nil {
		return 0, err
	}
	if len(conflicting) > 0 {
		return 0, ErrConflict
	}
	queries := New(tx)
	for _, image := range images {
		if err := queries.InsertImage(ctx, InsertImageParams{ID: image.ID, MediaType: image.MediaType, Data: image.Data}); err != nil {
			return 0, storage(err)
		}
	}
	var position int64
	at := recordedAt(s.now())
	for _, event := range events {
		if !jsontext.Value(event.Data).IsValid() || !jsontext.Value(event.Metadata).IsValid() {
			return 0, errors.New("event data and metadata must be JSON")
		}
		position, err = queries.InsertEvent(ctx, InsertEventParams{
			Type:       event.Type,
			Data:       event.Data,
			Metadata:   event.Metadata,
			RecordedAt: at,
		})
		if err != nil {
			return 0, storage(err)
		}
		for _, tag := range event.Tags {
			if err := queries.InsertTag(ctx, InsertTagParams{Tag: tag, Position: position}); err != nil {
				return 0, storage(err)
			}
		}
	}
	if s.also != nil {
		if err := s.also(ctx, queries); err != nil {
			return 0, storage(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, storage(err)
	}
	s.notify.Publish()
	return position, nil
}

func (s *EventStore) Image(ctx context.Context, id string) (Image, error) {
	row, err := New(s.db).GetImage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, ErrImageNotFound
	}
	if err != nil {
		return Image{}, err
	}
	return Image{ID: id, MediaType: row.MediaType, Data: row.Data}, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Built by hand because sqlc can't parse SQLite's json functions.
func read(ctx context.Context, db querier, query Query, after int64, limit int) ([]StoredEvent, error) {
	if len(query) == 0 {
		return nil, nil
	}
	var items []string
	var args []any
	for _, item := range query {
		sql, itemArgs := itemSQL(item, after)
		items = append(items, sql)
		args = append(args, itemArgs...)
	}
	sql := `select e.position, e.type,
		(select json_group_array(tag order by tag) from event_tags where position = e.position),
		e.data, e.metadata, e.recorded_at
		from events e where e.position in (` + strings.Join(items, " union ") + `) order by e.position`
	if limit > 0 {
		sql += " limit ?"
		args = append(args, limit)
	}
	rows, err := db.QueryContext(ctx, sql, args...)
	if err != nil {
		return nil, storage(err)
	}
	defer rows.Close()
	var events []StoredEvent
	for rows.Next() {
		var event StoredEvent
		var tags string
		if err := rows.Scan(&event.Position, &event.Type, &tags, &event.Data, &event.Metadata, &event.RecordedAt); err != nil {
			return nil, storage(err)
		}
		if err := json.Unmarshal([]byte(tags), &event.Tags); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, storage(rows.Err())
}

func itemSQL(item QueryItem, after int64) (string, []any) {
	var args []any
	var sql string
	if len(item.Tags) == 0 {
		sql = "select position from events e where e.position > ?"
		args = append(args, after)
	} else {
		sql = "select t0.position from event_tags t0"
		for i, tag := range item.Tags[1:] {
			alias := fmt.Sprintf("t%d", i+1)
			sql += " join event_tags " + alias + " on " + alias + ".position = t0.position and " + alias + ".tag = ?"
			args = append(args, tag)
		}
		sql += " join events e on e.position = t0.position where t0.tag = ? and t0.position > ?"
		args = append(args, item.Tags[0], after)
	}
	if item.Until > 0 {
		sql += " and e.position <= ?"
		args = append(args, item.Until)
	}
	if len(item.Types) > 0 {
		sql += " and e.type in (?" + strings.Repeat(", ?", len(item.Types)-1) + ")"
		for _, eventType := range item.Types {
			args = append(args, eventType)
		}
	}
	return sql, args
}
