package parity

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

func TestStoreRunnerRefusesUntrustedFixturePathsAndSetup(t *testing.T) {
	const localSetup = `{"store":"ledger","commands":`
	for _, test := range []struct {
		name  string
		input Case
	}{
		{"foreign command", Case{Args: []string{"runtime", "other", "check", "ledger"}}},
		{"missing path", Case{Args: []string{"runtime", "store", "check"}}},
		{"path outside the fixture", Case{Args: []string{"runtime", "store", "check", "../ledger"}}},
		{"file outside the fixture", Case{Files: map[string][]byte{"../ledger": {1}}}},
		{"malformed setup", Case{Files: map[string][]byte{"setup.json": []byte(`{`)}}},
		{"store outside the fixture", Case{Files: map[string][]byte{"setup.json": []byte(`{"store":"../ledger"}`)}}},
		{"foreign setup command", Case{Files: map[string][]byte{"setup.json": []byte(localSetup + `[["runtime","other","check","ledger"]]}`)}}},
		{"failed setup command", Case{Files: map[string][]byte{"setup.json": []byte(localSetup + `[["runtime","store","check","missing","--target=stub","--run-scope=run:parity"]]}`)}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := storeRunner(t.Context(), test.input)
			if result != nil || !errors.Is(err, errStoreFixture) {
				t.Fatalf("bad fixture returned %q, %v", result, err)
			}
		})
	}
}

func TestStoreFixtureAcquireFailureLeavesNoOwnerBehind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	if err := initializeStoreFixture(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	held, err := store.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := held.Acquire(t.Context(), "target:stub")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := errors.Join(held.Close(), lease.Close()); err != nil {
			t.Error(err)
		}
	})
	if err := initializeStoreFixture(t.Context(), path); !errors.Is(err, provider.ErrConflict) {
		t.Fatal("competing fixture acquired an owned store", err)
	}
	// Closing the store before its lease is supported by the durable store API.
	if err := errors.Join(held.Close(), lease.Close()); err != nil {
		t.Fatal(err)
	}
	if err := initializeStoreFixture(t.Context(), path); err != nil {
		t.Fatal("failed acquisition or cleanup retained ownership", err)
	}
}
