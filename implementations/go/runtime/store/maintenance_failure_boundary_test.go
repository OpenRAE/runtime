package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/digest"
)

func TestSQLiteMaintenanceRefusesUnavailableFilesAndConnections(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir()
	seedCut(t, path, 1)
	engine, err := openSQLite(ctx, filepath.Join(path, databaseName), "rw")
	expectStoreError(t, err, nil)
	expectStoreError(t, engine.connection.Close(), nil)
	t.Cleanup(func() { expectStoreError(t, engine.close(), nil) })
	for name, call := range map[string]func() error{
		"connection health":     func() error { return validateSQLite(ctx, engine) },
		"initialization":        func() error { return initializeSQLite(ctx, engine) },
		"journal normalization": func() error { return validateCopy(ctx, engine, maintenanceArgs{}, "delete", false) },
	} {
		t.Run(name, func(t *testing.T) {
			if callErr := call(); callErr == nil {
				t.Fatal("closed SQL connection supplied maintenance authority")
			}
		})
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	expectStoreError(t, stepBackup(canceled, nil), context.Canceled)
	for _, name := range []string{"", strings.Repeat("x", 4097), "bad\x00path"} {
		if !strings.ContainsRune(name, 0) && validCopyPath(name) {
			t.Fatal("invalid copy path was admitted")
		}
		_, pathErr := storeDirectory(name)
		expectStoreError(t, pathErr, errInvalidScope)
	}
	expectStoreError(t, restore(ctx, maintenanceArgs{}), errInvalidScope)
	expectStoreError(t, restore(ctx, maintenanceArgs{backup: "backup", store: ""}), errInvalidScope)
	missing := filepath.Join(t.TempDir(), "parent-file")
	expectStoreError(t, os.WriteFile(missing, nil, 0o600), nil)
	registry, err := NewSQLite(filepath.Join(missing, "nested"))
	expectStoreError(t, err, nil)
	if _, err = registry.Acquire(ctx, ledgerTestTarget); err == nil {
		t.Fatal("non-directory parent supplied store ownership")
	}
	expectStoreError(t, registry.Close(), nil)
	copyPath := t.TempDir()
	expectStoreError(t, os.Chmod(copyPath, privateDirectory), nil)
	root, dir, id, err := writableDirectory(copyPath, true, true)
	expectStoreError(t, err, nil)
	destination := copyDirectory{path: root.Name(), root: root, dir: dir, id: id}
	expectStoreError(t, root.Close(), nil)
	if _, err := destination.stage("fixture-"); err == nil {
		t.Fatal("closed directory created a staged image")
	}
	expectStoreError(t, dir.Close(), nil)
	expectStoreError(t, closeCopyDirectory(root, dir), errUnavailableStore)
	if err := syncFile(root, "missing"); err == nil {
		t.Fatal("closed directory synchronized an image")
	}
	if _, err := restoreDestination(destination, true); err == nil {
		t.Fatal("closed directory supplied a restore destination")
	}
	if _, err := retainPrevious(ctx, maintenanceArgs{}, destination, "", nil); err != nil {
		t.Fatal("absent previous image unexpectedly needed a connection", err)
	}
	absent := copyDirectory{path: filepath.Join(t.TempDir(), "missing")}
	if err := prepareCopy(ctx, nil, absent, "stage", "delete", maintenanceArgs{}, false); err == nil {
		t.Fatal("missing destination supplied a backup")
	}
}

func TestLedgerEncodingAndRetainedRowsRejectMalformedValues(t *testing.T) {
	ctx := t.Context()
	broken := json.RawMessage(`{`)
	if _, err := encode(broken); err == nil {
		t.Fatal("unreadable payload supplied a ledger cell")
	}
	if err := putValue(ctx, nil, cellKey{}, broken); err == nil {
		t.Fatal("unreadable payload reached a row writer")
	}
	entry := cell{data: []byte(`true`), hash: digest.SHA256([]byte(`true`))}
	expectStoreError(t, check(entry), errCorruptStore)
	engine := &memoryTransaction{base: map[cellKey]cell{}, changes: map[cellKey]cell{}}
	expectStoreError(t, engine.put(ctx, cellKey{family: "history", id: "new"}, sealTestRow(t, `{}`)), nil)
	expectStoreError(t, engine.put(ctx, cellKey{family: "history", id: "removed"}, sealTestRow(t, `{}`)), nil)
	_, err := engine.deleteRange(ctx, "history", "removed", "removed\x00")
	expectStoreError(t, err, nil)
	count := 0
	expectStoreError(t, engine.scan(ctx, "history", func(id string, _ cell) error {
		count++
		if id != "new" {
			t.Fatal("deleted row appeared in transaction scan")
		}
		return nil
	}), nil)
	if count != 1 {
		t.Fatal("new transaction row was absent from its scan")
	}
	rejected := errors.New("synthetic admission failure")
	if !errors.Is(new(ledger).releaseFailedAdmission(rejected), rejected) {
		t.Fatal("failed in-memory admission lost its error")
	}
}
