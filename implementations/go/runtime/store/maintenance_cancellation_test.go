package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// cancelOnFile cancels its context when a file that matches pattern exists.
type cancelOnFile struct {
	context.Context //nolint:containedctx // This test context extends its parent.

	cancel  context.CancelFunc
	pattern string
}

func (c cancelOnFile) Err() error {
	if found, err := filepath.Glob(c.pattern); err != nil || len(found) > 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestSQLiteMaintenanceCancellationKeepsTheDestination(t *testing.T) {
	dir := openTestCopyDirectory(t)
	source, destination := filepath.Join(dir.path, "source"), filepath.Join(dir.path, "destination")
	image := filepath.Join(dir.path, "image.sqlite3")
	seedCut(t, source, 1)
	seedCut(t, destination, 2)
	maintenance(t, 0, "backup", source, image)
	for _, c := range []struct{ name, verb, from, to, kept, stage string }{
		{"backup", "backup", source, image, "image.sqlite3", filepath.Join(dir.path, ".backup-*")},
		{"restore", restoreVerb, image, destination, filepath.Join("destination", databaseName), filepath.Join(destination, ".restore-*")},
		{"retained copy", restoreVerb, image, destination, filepath.Join("destination", databaseName), filepath.Join(destination, ".pre-restore-*")},
	} {
		t.Run(c.name, func(t *testing.T) {
			before, err := dir.root.Lstat(c.kept)
			expectStoreError(t, err, nil)
			cancelMaintenance(t, c.stage, c.verb, c.from, c.to)
			after, err := dir.root.Lstat(c.kept)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("cancelled %s replaced the destination: %v", c.verb, err)
			}
			for _, pattern := range []string{filepath.Join(dir.path, ".*"), filepath.Join(destination, ".*restore-*")} {
				if left, globErr := filepath.Glob(pattern); globErr != nil || len(left) != 0 {
					t.Fatalf("temporary files = %v, %v, want none", left, globErr)
				}
			}
		})
	}
	checkRestoredCut(t, destination, 2)
}

// cancelMaintenance runs one replacement and cancels it when stage exists.
func cancelMaintenance(t *testing.T, stage, verb, from, to string) {
	t.Helper()
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, diagnostics bytes.Buffer
	args := []string{verb, from, to, "--replace", "--target=stub", "--run-scope=run:default"}
	code := RunMaintenance(cancelOnFile{parent, cancel, stage}, args, &out, &diagnostics)
	if parent.Err() == nil {
		t.Fatal("the command did not create its temporary file")
	}
	if code != 1 || out.Len() != 0 || diagnostics.String() != "control-plane-store-"+verb+"-failed\n" {
		t.Fatalf("cancelled %s = %d, %q, %q, want the fixed failure", verb, code, out.String(), diagnostics.String())
	}
}
