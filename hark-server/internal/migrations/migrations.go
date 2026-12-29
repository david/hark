package migrations

import (
	"cmp"
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed *.sql
var files embed.FS

// _txlock=immediate takes the write lock at BEGIN, so an append's conflict check and inserts are atomic.
const pragmas = "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"

// uri escapes the path, as SQLite would end it at a # or a ?, and open another file.
func uri(path string) string { return "file:" + (&url.URL{Path: path}).EscapedPath() }

func Open(ctx context.Context, log *slog.Logger, path string, now func() time.Time) (*sql.DB, error) {
	db, err := sql.Open("sqlite", uri(path)+pragmas)
	if err != nil {
		return nil, err
	}
	if err := up(ctx, log, db, path, files, now, pastContext(now), skillDescriptions(), pastTitles(now), imageDimensions()); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func up(ctx context.Context, log *slog.Logger, db *sql.DB, path string, fsys fs.FS, now func() time.Time, goMigrations ...*goose.Migration) error {
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithGoMigrations(goMigrations...))
	if err != nil {
		return err
	}
	version, err := provider.GetDBVersion(ctx)
	if err != nil {
		return err
	}
	known := newest(provider.ListSources())
	if version > known {
		return fmt.Errorf("the database %s is at version %d, but this hark only knows versions up to %d: a newer hark has used it. Install that hark or a newer one", path, version, known)
	}
	backedUp := ""
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return err
	}
	if pending && version > 0 && !(version == vacuum-1 && known <= unwritten) {
		if backedUp, err = backup(ctx, log, db, path, version, now()); err != nil {
			return err
		}
	}
	results, err := provider.Up(ctx)
	for _, r := range results {
		log.Info("migration applied", "version", r.Source.Version, "file", r.Source.Path, "duration", r.Duration)
	}
	if err == nil && backedUp != "" {
		prune(log, path, backedUp)
	}
	return err
}

func newest(sources []*goose.Source) int64 {
	var version int64
	for _, s := range sources {
		version = max(version, s.Version)
	}
	return version
}

// vacuum is the migration that only gives back space, and those after it up to unwritten only add empty tables. They
// need no backup: they change no data, and a vacuum that a full disk stops would otherwise add one at every restart,
// until they push the good ones out.
const (
	vacuum    = 20
	unwritten = 21
)

const keepBackups = 3

var backupSuffix = regexp.MustCompile(`^(\d+)-(\d{8}T\d{6}Z)$`)

// The backup this run wrote is never removed, whatever its name sorts as.
// Only files named exactly <db>.bak-<version>-<time> are ever removed.
func prune(log *slog.Logger, path, current string) {
	dir, prefix := filepath.Dir(path), filepath.Base(path)+".bak-"
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Warn("listing backups failed", "dir", dir, "error", err)
		return
	}
	type found struct {
		name, time string
		version    int
	}
	var backups []found
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.Type().IsRegular() || filepath.Join(dir, e.Name()) == filepath.Join(current) {
			continue
		}
		m := backupSuffix.FindStringSubmatch(rest)
		if m == nil {
			continue
		}
		v, _ := strconv.Atoi(m[1])
		backups = append(backups, found{e.Name(), m[2], v})
	}
	slices.SortFunc(backups, func(a, b found) int {
		return cmp.Or(strings.Compare(b.time, a.time), b.version-a.version)
	})
	for _, b := range backups[min(keepBackups-1, len(backups)):] {
		if err := os.Remove(filepath.Join(dir, b.name)); err != nil {
			log.Warn("removing old backup failed", "backup", filepath.Join(dir, b.name), "error", err)
			continue
		}
		log.Info("old backup removed", "backup", filepath.Join(dir, b.name))
	}
}

// No backup, no migration: a migration may rewrite stored events.
func backup(ctx context.Context, log *slog.Logger, db *sql.DB, path string, version int64, now time.Time) (string, error) {
	target := fmt.Sprintf("%s.bak-%d-%s", path, version, now.UTC().Format("20060102T150405Z"))
	// Written under another name first: one cut short, by a full disk or a crash, would otherwise pass for a backup,
	// keep its space, and push a good one out when they are pruned.
	partial := path + ".bak-partial"
	remove := func() {
		os.Remove(partial)
		os.Remove(partial + "-journal")
	}
	remove()
	defer remove()
	_, err := db.ExecContext(ctx, "VACUUM INTO '"+strings.ReplaceAll(partial, "'", "''")+"'")
	if err == nil {
		if _, missing := os.Lstat(target); missing == nil {
			err = fs.ErrExist
		} else {
			err = os.Rename(partial, target)
		}
	}
	if err != nil {
		return "", fmt.Errorf("back up database before migrating to %s: %w", target, err)
	}
	log.Info("database backed up before migrating", "version", version, "backup", target)
	return target, nil
}
