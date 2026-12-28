package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/pressly/goose/v3"
)

// pastTitles gives every session created before session-titled the title hark gives a session created without one,
// "Untitled session N", N counting in creation order. A session that already has a title keeps it, so the migration
// is a no-op when it runs again.
func pastTitles(now func() time.Time) *goose.Migration {
	return goose.NewGoMigration(9, &goose.GoFunc{RunTx: func(ctx context.Context, tx *sql.Tx) error {
		return addPastTitles(ctx, tx, func() string { return now().UTC().Format("2006-01-02T15:04:05.000Z") })
	}}, nil)
}

func addPastTitles(ctx context.Context, tx *sql.Tx, recordedAt func() string) error {
	var last int64
	err := tx.QueryRowContext(ctx, `select coalesce(max(json_extract(cast(data as text), '$.placeholder')), 0) from events where type = 'session-titled.v1' and json_type(cast(data as text), '$.placeholder') = 'integer'`).Scan(&last)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `select json_extract(cast(data as text), '$.sessionId') from events where type = 'session-created.v1'
		and json_extract(cast(data as text), '$.sessionId') not in (select json_extract(cast(data as text), '$.sessionId') from events where type = 'session-titled.v1')
		order by position`)
	if err != nil {
		return err
	}
	var sessions []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		sessions = append(sessions, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(sessions) == 0 {
		return nil
	}
	at := recordedAt()
	for i, id := range sessions {
		n := last + int64(i) + 1
		var position int64
		err := tx.QueryRowContext(ctx, `insert into events (type, data, metadata, recorded_at) values ('session-titled.v1', cast(json_object('sessionId', ?, 'title', ?, 'placeholder', ?) as blob), cast(? as blob), ?) returning position`,
			id, fmt.Sprintf("Untitled session %d", n), n, `{"actor":"system","client":"none"}`, at).Scan(&position)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `insert into event_tags (tag, position) values (?, ?)`, "session:"+id, position); err != nil {
			return err
		}
	}
	return nil
}
