package harktest

import (
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/david/hark/hark-server/internal/migrations"
)

func DB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := migrations.Open(t.Context(), slog.New(slog.DiscardHandler), filepath.Join(t.TempDir(), "hark.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

var Start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func Clock() func() time.Time {
	var mu sync.Mutex
	next := Start
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now := next
		next = next.Add(time.Second)
		return now
	}
}

func IDs() func() uuid.UUID {
	var mu sync.Mutex
	var n int
	return func() uuid.UUID {
		mu.Lock()
		defer mu.Unlock()
		n++
		return uuid.MustParse(fmt.Sprintf("00000000-0000-7000-8000-%012d", n))
	}
}
