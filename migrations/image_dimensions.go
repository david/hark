package migrations

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/pressly/goose/v3"
)

// imageDimensions gives every image of a past message its width and height, read from its stored bytes. Those of an
// image whose bytes are gone or can't be read are "unknown".
func imageDimensions() *goose.Migration {
	return goose.NewGoMigration(15, &goose.GoFunc{RunTx: addImageDimensions}, nil)
}

func addImageDimensions(ctx context.Context, tx *sql.Tx) error {
	type reference struct {
		position int64
		index    int
		id       string
	}
	var references []reference
	rows, err := tx.QueryContext(ctx, `select e.position, i.key, json_extract(i.value, '$.id') from events e, json_each(cast(e.data as text), '$.images') i
		where e.type = 'message-received.v1' and json_type(i.value, '$.dimensions') is null`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r reference
		if err := rows.Scan(&r.position, &r.index, &r.id); err != nil {
			rows.Close()
			return err
		}
		references = append(references, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	known := map[string]string{}
	for _, r := range references {
		dimensions, ok := known[r.id]
		if !ok {
			var data []byte
			err := tx.QueryRowContext(ctx, `select data from images where id = ?`, r.id).Scan(&data)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if dimensions, err = storedDimensions(data); err != nil {
				return err
			}
			known[r.id] = dimensions
		}
		if _, err := tx.ExecContext(ctx, `update events set data = cast(json_insert(cast(data as text), ?, json(?)) as blob) where position = ?`,
			fmt.Sprintf("$.images[%d].dimensions", r.index), dimensions, r.position); err != nil {
			return err
		}
	}
	return nil
}

func storedDimensions(data []byte) (string, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return `"unknown"`, nil
	}
	value, err := json.Marshal(struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}{config.Width, config.Height})
	return string(value), err
}
