//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const lockProbeEnv = "RAES_GO_TEST_LOCK_PROBE"

// A forked process shares the open file descriptions of its parent. A duplicated descriptor does the same.
// An explicit unlock on close would release the locks of the process that still holds the descriptions.
func TestOwnerCloseKeepsLocksOfSharedDescriptions(t *testing.T) {
	path := t.TempDir()
	owner, err := acquireLocal(t.Context(), path, true, false)
	expectStoreError(t, err, nil)
	directory, lock := duplicateDescriptor(t, owner.dir), duplicateDescriptor(t, owner.lock)
	expectStoreError(t, owner.close(), nil)
	for _, c := range []struct {
		name, path string
		shared     *os.File
	}{
		{"store directory", path, directory},
		{"owner file", filepath.Join(path, lockName), lock},
	} {
		t.Run(c.name, func(t *testing.T) {
			if state := probeLock(t, c.path); state != "held" {
				t.Fatalf("lock after owner close = %s, want held", state)
			}
			expectStoreError(t, c.shared.Close(), nil)
			if state := probeLock(t, c.path); state != "free" {
				t.Fatalf("lock after last close = %s, want free", state)
			}
		})
	}
}

func duplicateDescriptor(t *testing.T, file *os.File) *os.File {
	t.Helper()
	descriptor, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	duplicate := os.NewFile(uintptr(descriptor), file.Name())
	t.Cleanup(func() { _ = duplicate.Close() })
	return duplicate
}

// probeLock tries the lock from another process and returns "held" or "free".
func probeLock(t *testing.T, path string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLockProbe$") //nolint:gosec // Execute this test binary with a fixed child test selector.
	command.Env = append(os.Environ(), lockProbeEnv+"="+path)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("lock probe failed: %v\n%s", err, output)
	}
	state, _, _ := strings.Cut(string(output), "\n")
	return state
}

func TestLockProbe(t *testing.T) {
	path := os.Getenv(lockProbeEnv)
	if path == "" {
		t.Skip("child process fixture")
	}
	file, err := os.Open(path) //nolint:gosec // The parent test supplies its own temporary path.
	expectStoreError(t, err, nil)
	defer func() { _ = file.Close() }()
	state := "free"
	lockErr := host.tryLock(file)
	if errors.Is(lockErr, provider.ErrConflict) {
		state, lockErr = "held", nil
	}
	expectStoreError(t, lockErr, nil)
	_, err = os.Stdout.WriteString(state + "\n")
	expectStoreError(t, err, nil)
}
