// Package rawlog stores every line a runtime and hark exchanged, outside the event log. Nothing reads it to make events.
package rawlog

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"hark/core"
)

const (
	batchLines    = 100
	batchInterval = 50 * time.Millisecond
	buffered      = 1000
)

type Writer struct {
	db   *sql.DB
	now  func() time.Time
	log  *slog.Logger
	rows chan core.InsertRuntimeMessageParams
	done chan struct{}

	mu     sync.RWMutex
	closed bool
}

func Start(db *sql.DB, now func() time.Time, log *slog.Logger) *Writer {
	w := &Writer{db: db, now: now, log: log, rows: make(chan core.InsertRuntimeMessageParams, buffered), done: make(chan struct{})}
	go w.run()
	return w
}

// Record queues one line. A full queue blocks the caller rather than dropping the line; after Close it is ignored.
func (w *Writer) Record(sessionID, turnID, direction string, data []byte) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return
	}
	w.rows <- core.InsertRuntimeMessageParams{
		SessionID:  sessionID,
		TurnID:     sql.NullString{String: turnID, Valid: turnID != ""},
		Direction:  direction,
		RecordedAt: w.now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Data:       data,
	}
}

func (w *Writer) Close() {
	w.mu.Lock()
	w.closed = true
	close(w.rows)
	w.mu.Unlock()
	<-w.done
}

func (w *Writer) run() {
	defer close(w.done)
	var batch []core.InsertRuntimeMessageParams
	timer := time.NewTimer(batchInterval)
	timer.Stop()
	flush := func() {
		if len(batch) > 0 {
			if err := w.insert(batch); err != nil {
				w.log.Error("storing raw runtime messages failed", "lines", len(batch), "err", err)
			}
			batch = batch[:0]
		}
	}
	for {
		select {
		case row, ok := <-w.rows:
			if !ok {
				flush()
				return
			}
			if len(batch) == 0 {
				timer.Reset(batchInterval)
			}
			if batch = append(batch, row); len(batch) >= batchLines {
				timer.Stop()
				flush()
			}
		case <-timer.C:
			flush()
		}
	}
}

func (w *Writer) insert(batch []core.InsertRuntimeMessageParams) error {
	ctx := context.Background()
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	queries := core.New(tx)
	for _, row := range batch {
		if err := queries.InsertRuntimeMessage(ctx, row); err != nil {
			return err
		}
	}
	return tx.Commit()
}
