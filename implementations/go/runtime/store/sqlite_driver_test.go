package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestSQLiteDriverSettings(t *testing.T) {
	dir := t.TempDir()
	createLedger(t, dir)
	conn, err := openSQLite(t.Context(), filepath.Join(dir, databaseName), "rw")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.close() }()
	for pragma, want := range map[string]string{
		"journal_mode": "wal", "busy_timeout": "2000", "synchronous": "2", "foreign_keys": "1", "trusted_schema": "0",
	} {
		var got string
		if err := conn.connection.QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", pragma, got, err, want)
		}
	}
}

func TestSQLiteFailureClasses(t *testing.T) {
	dir := t.TempDir()
	createLedger(t, dir)
	path := filepath.Join(dir, databaseName)
	first, second := rawSQLite(t, path), rawSQLite(t, path)
	tx, err := first.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = second.BeginTx(t.Context(), nil); !errors.Is(sqlFailure(t.Context(), err), provider.ErrConflict) {
		t.Errorf("second writer = %v", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	foreign := filepath.Join(dir, "foreign.sqlite3")
	if err = os.WriteFile(foreign, []byte("This is not a database file. It has enough bytes for a header check by the engine......................."), privateFile); err != nil {
		t.Fatal(err)
	}
	conn, err := openSQLite(t.Context(), foreign, "rw")
	if err == nil {
		err = validateSQLite(t.Context(), conn)
		_ = conn.close()
	}
	if !errors.Is(err, errCorruptStore) {
		t.Errorf("foreign file = %v", err)
	}
}

func TestSQLiteSidecarsArePrivateAtOpen(t *testing.T) {
	dir := t.TempDir()
	createLedger(t, dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = preparePrivateSidecars(root); err != nil {
		t.Fatal(err)
	}
	conn := rawSQLite(t, filepath.Join(dir, databaseName))
	var count int
	if err = conn.QueryRowContext(t.Context(), "SELECT count(*) FROM "+ledgerTable).Scan(&count); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		info, statErr := root.Lstat(databaseName + suffix)
		if statErr != nil || info.Mode().Perm() != privateFile {
			t.Errorf("%s = %v, %v", suffix, info, statErr)
		}
	}
}

func TestSQLiteSidecarPreparationRefusals(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	for kind, test := range map[string]struct {
		prepare func(path string) error
		want    error
	}{
		"missing database": {func(string) error { return nil }, errUnavailableStore},
		"directory":        {func(path string) error { return os.Mkdir(path, privateDirectory) }, errUnavailableStore},
		"short file":       {func(path string) error { return os.WriteFile(path, []byte("short"), privateFile) }, nil},
		"linked sidecar": {func(path string) error {
			header := []byte("SQLite format 3\x00\x10\x00\x02\x02")
			return errors.Join(os.WriteFile(path, header, privateFile), os.Symlink(outside, path+"-wal"))
		}, errUnavailableStore},
	} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err = errors.Join(err, test.prepare(filepath.Join(dir, databaseName))); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			if err = preparePrivateSidecars(root); !errors.Is(err, test.want) {
				t.Errorf("preparation = %v; want %v", err, test.want)
			}
			if _, err = root.Lstat(databaseName + "-shm"); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused preparation created a file: %v", err)
			}
		})
	}
	if _, err := os.Lstat(outside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("preparation followed the link: %v", err)
	}
}

func TestSQLiteBackupCancellationAndRetry(t *testing.T) {
	dir := t.TempDir()
	createLedger(t, dir)
	source := rawSQLite(t, filepath.Join(dir, databaseName))
	// The copy must take more than one step of 128 pages.
	if _, err := source.ExecContext(t.Context(), "CREATE TABLE filler AS WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 400) SELECT randomblob(4096) AS data FROM n"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "copy.sqlite3")
	if err := os.WriteFile(target, nil, privateFile); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := copySQLite(cancelled, source, target); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled copy = %v", err)
	}
	if err := copySQLite(t.Context(), source, target); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := rawSQLite(t, target).QueryRowContext(t.Context(), "SELECT count(*) FROM filler").Scan(&rows); err != nil || rows != 400 {
		t.Fatalf("copied rows = %d, %v", rows, err)
	}
}

func rawSQLite(t *testing.T, path string) *sql.Conn {
	t.Helper()
	store, err := openSQLite(t.Context(), path, "rw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.close() })
	return store.connection
}

func createLedger(t *testing.T, dir string) {
	t.Helper()
	store := sqliteFixture(t, dir)
	if err := store.AdmitRuntime(t.Context(), "target:stub", "run:default"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}
