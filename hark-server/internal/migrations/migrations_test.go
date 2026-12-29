package migrations

import (
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var log = slog.New(slog.DiscardHandler)

var at = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func fsOf(n int) fstest.MapFS {
	m := fstest.MapFS{
		"00001_a.sql": {Data: []byte("-- +goose Up\nCREATE TABLE t (v TEXT);\nINSERT INTO t VALUES ('old');\n")},
		"00002_b.sql": {Data: []byte("-- +goose Up\nUPDATE t SET v = 'new';\n")},
	}
	for name := range m {
		if name[:5] > fmt.Sprintf("%05d", n) {
			delete(m, name)
		}
	}
	return m
}

func run(t *testing.T, path string, n int, now time.Time) error {
	t.Helper()
	db, err := sql.Open("sqlite", uri(path)+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return up(t.Context(), log, db, path, fsOf(n), func() time.Time { return now })
}

func value(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", uri(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err := db.QueryRow("SELECT v FROM t").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func backups(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "*.bak-*"))
	return m
}

func TestBackupBeforePendingMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.sqlite")
	if err := run(t, path, 1, at); err != nil {
		t.Fatal(err)
	}
	if got := backups(t, dir); len(got) != 0 {
		t.Fatalf("fresh database was backed up: %v", got)
	}
	if err := run(t, path, 2, at); err != nil {
		t.Fatal(err)
	}
	want := path + ".bak-1-20260102T030405Z"
	if got := backups(t, dir); len(got) != 1 || got[0] != want {
		t.Fatalf("backups = %v, want %s", got, want)
	}
	if v := value(t, want); v != "old" {
		t.Fatalf("backup value = %q", v)
	}
	if v := value(t, path); v != "new" {
		t.Fatalf("migrated value = %q", v)
	}
}

func TestNothingPendingNoBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	for range 2 {
		if err := run(t, path, 2, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := backups(t, dir); len(got) != 0 {
		t.Fatalf("backups = %v", got)
	}
}

func TestANewerDatabaseIsRefusedAndLeftAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	if err := run(t, path, 2, at); err != nil {
		t.Fatal(err)
	}

	err := run(t, path, 1, at)

	want := "the database " + path + " is at version 2, but this hark only knows versions up to 1: a newer hark has used it. Install that hark or a newer one"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
	if got := backups(t, dir); len(got) != 0 {
		t.Fatalf("backups = %v", got)
	}
}

func TestBackupFailureStopsMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	if err := run(t, path, 1, at); err != nil {
		t.Fatal(err)
	}
	target := path + ".bak-1-20260102T030405Z"
	if err := os.WriteFile(target, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(t, path, 2, at)
	if err == nil || !strings.Contains(err.Error(), target) {
		t.Fatalf("err = %v, want it to name %s", err, target)
	}
	if v := value(t, path); v != "old" {
		t.Fatalf("database changed: %q", v)
	}
	if got := backups(t, dir); len(got) != 1 {
		t.Fatalf("backups = %v, want only what was in the way", got)
	}
}

func TestPruneKeepsNewestThree(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.sqlite")
	if err := run(t, path, 1, at); err != nil {
		t.Fatal(err)
	}
	keep := []string{
		"events.sqlite.bak-1-20250101T000000Z",
		"events.sqlite.bak-1-20250102T000000Z",
		"events.sqlite.bak-1-20250103T000000Z",
		"events.sqlite.bak-1-20250104T000000Z",
		"events.sqlite.bak-1-20250105T000000Z",
	}
	unrelated := []string{"events.sqlite.bak-x", "events.sqlite.bak-1-2025", "other.sqlite.bak-1-20240101T000000Z", "events.sqlite.bak-1-20240101T000000Z.old", "notes.txt"}
	for _, n := range append(slices.Clone(keep), unrelated...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(t, path, 2, at); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range backups(t, dir) {
		got = append(got, filepath.Base(b))
	}
	slices.Sort(got)
	want := []string{"events.sqlite.bak-1-20240101T000000Z.old", "events.sqlite.bak-1-2025", "events.sqlite.bak-x", "events.sqlite.bak-1-20250104T000000Z", "events.sqlite.bak-1-20250105T000000Z", "events.sqlite.bak-1-20260102T030405Z", "other.sqlite.bak-1-20240101T000000Z"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestPruneKeepsTheNewBackupEvenIfOlderOnesSortLater(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	if err := run(t, path, 1, at); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"20300101", "20300102", "20300103"} {
		os.WriteFile(filepath.Join(dir, "hark.db.bak-1-"+d+"T000000Z"), []byte("x"), 0o600)
	}
	if err := run(t, path, 2, at); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak-1-20260102T030405Z"); err != nil {
		t.Fatal(err)
	}
	if got := backups(t, dir); len(got) != 3 {
		t.Fatalf("backups = %v", got)
	}
}

func TestFailedMigrationRemovesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	if err := run(t, path, 1, at); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"20250101", "20250102", "20250103"} {
		os.WriteFile(filepath.Join(dir, "hark.db.bak-1-"+d+"T000000Z"), []byte("x"), 0o600)
	}
	db, err := sql.Open("sqlite", uri(path)+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bad := fsOf(1)
	bad["00002_b.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nSELECT * FROM missing;\n")}
	if err := up(t.Context(), log, db, path, bad, func() time.Time { return at }); err == nil {
		t.Fatal("migration should fail")
	}
	if got := backups(t, dir); len(got) != 4 {
		t.Fatalf("backups = %v, want the 3 old ones and the new one", got)
	}
}

func TestABackupCutShortByACrashIsNeitherKeptNorCounted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	if err := run(t, path, 1, at); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".bak-partial", ".bak-partial-journal"} {
		if err := os.WriteFile(path+name, []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(t, path, 2, at); err != nil {
		t.Fatal(err)
	}
	if got, want := backups(t, dir), path+".bak-1-20260102T030405Z"; len(got) != 1 || got[0] != want {
		t.Fatalf("backups = %v, want %s", got, want)
	}
}

func TestOnlyGivingBackSpaceNeedsNoBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hark.db")
	upTo := func(last int, now time.Time) {
		t.Helper()
		db, err := sql.Open("sqlite", uri(path)+pragmas)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		fsys := fstest.MapFS{}
		for v := 1; v <= last; v++ {
			fsys[fmt.Sprintf("%05d_m.sql", v)] = &fstest.MapFile{Data: []byte("-- +goose Up\nSELECT 1;\n")}
		}
		if err := up(t.Context(), log, db, path, fsys, func() time.Time { return now }); err != nil {
			t.Fatal(err)
		}
	}
	upTo(vacuum-1, at)
	upTo(vacuum, at)
	if got := backups(t, dir); len(got) != 0 {
		t.Fatalf("backups = %v", got)
	}
	upTo(vacuum+1, at)
	if got := backups(t, dir); len(got) != 1 {
		t.Fatalf("backups = %v, want one before the next migration", got)
	}
}

func TestADatabaseIsTheFileAtItsPath(t *testing.T) {
	for _, path := range []string{"data/hark.db", "a b/hark 1.db", "a#b/hark#1.db", "a?b/hark?mode=memory.db", "a%41b/hark%20.db"} {
		for _, relative := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, relative %t", path, relative), func(t *testing.T) {
				dir, path := t.TempDir(), path
				t.Chdir(dir)
				if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				// It is there already, made by something that takes the name as it is.
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				before, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if !relative {
					path = filepath.Join(dir, path)
				}
				db, err := Open(t.Context(), log, path, time.Now)
				if err != nil {
					t.Fatal(err)
				}
				for pragma, want := range map[string]string{"journal_mode": "wal", "busy_timeout": "5000", "foreign_keys": "1", "synchronous": "1"} {
					var got string
					if err := db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
						t.Errorf("%s is %q, %v; want %s", pragma, got, err, want)
					}
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				var files []string
				if err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
					if err == nil && !entry.IsDir() {
						files = append(files, file)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if path, _ := filepath.Abs(path); !slices.Equal(files, []string{path}) {
					t.Errorf("the files are %q, want only %q", files, path)
				}
				if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) || after.Size() == 0 {
					t.Errorf("the file that was there isn't the database: %v", err)
				}
			})
		}
	}
}
