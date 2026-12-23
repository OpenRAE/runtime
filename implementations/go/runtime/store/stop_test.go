package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/digest"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func testStopAdmission(stop string, revision int64) provider.StopAdmission {
	bound := execution.Binding{Target: ledgerTestTarget, Run: ledgerTestRun, RootID: ledgerTestRun, ExecutionID: ledgerTestRun}
	return provider.StopAdmission{
		Record: provider.StopRecord{Command: execution.StopCommand{Binding: bound, StopID: stop, Revision: revision, Cause: execution.EmergencyStop},
			ActorID: "operator", Scopes: []string{"role:operator"}, RecordedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		Audit: provider.AuditEvent{Timestamp: ledgerTestStamp, Action: "emergency_stop", Identity: "operator", Target: ledgerTestTarget, Allowed: true},
	}
}

func testEffectAdmission(epoch int64, id string) provider.EffectAdmission {
	bound := execution.Binding{Target: ledgerTestTarget, Run: ledgerTestRun, RootID: ledgerTestRun, ParentID: ledgerTestRun, ExecutionID: id, Epoch: epoch}
	return provider.EffectAdmission{Boundaries: []string{"native"},
		Grant: execution.EffectGrant{Binding: bound, Ancestors: []string{ledgerTestRun}, GrantID: "grant:" + id, RequestDigest: digest.SHA256([]byte(id)), Deadline: time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)}}
}

func TestStopFormat(t *testing.T) {
	t.Parallel()
	legacy, err := json.Marshal(catalog{Version: 1, Target: ledgerTestTarget, Run: ledgerTestRun})
	if err != nil {
		t.Fatal(err)
	}
	const original = `{"version":1,"target":"target:stub","run":"run:default","revision":0,"generation":0,"audit_sequence":0,"stopped":false}`
	if string(legacy) != original {
		t.Fatalf("catalog without a stop journal = %s", legacy)
	}
	root, child := stopKey(ledgerTestRun), stopKey(ledgerTestID)
	damage := map[string]func(*testing.T, *memory){
		"missing index": func(t *testing.T, m *memory) { t.Helper(); editCatalog(t, m, func(c *catalog) { c.Stops = nil }) },
		"unknown format": func(t *testing.T, m *memory) {
			t.Helper()
			editCatalog(t, m, func(c *catalog) { c.Stops.Format = 2 })
		},
		"wrong count": func(t *testing.T, m *memory) { t.Helper(); editCatalog(t, m, func(c *catalog) { c.Stops.Entries++ }) },
		"lost position": func(t *testing.T, m *memory) {
			t.Helper()
			editCatalog(t, m, func(c *catalog) { c.Stops.Position = 1 })
		},
		"missing entry":  func(_ *testing.T, m *memory) { delete(m.data, child) },
		"missing parent": func(_ *testing.T, m *memory) { delete(m.data, root) },
		"wrong key": func(_ *testing.T, m *memory) {
			m.data[stopKey("other")] = m.data[child]
			delete(m.data, child)
		},
		"changed ancestry": func(t *testing.T, m *memory) {
			t.Helper()
			editStop(t, m, child, func(e *stopEntry) { e.Ancestors = []string{"run:other"}; e.Execution.ParentID = "run:other" })
		},
		"unsorted boundaries": func(t *testing.T, m *memory) {
			t.Helper()
			editStop(t, m, root, func(e *stopEntry) { e.Boundaries = []string{"b", "a"} })
		},
		"stop of another execution": func(t *testing.T, m *memory) {
			t.Helper()
			editStop(t, m, root, func(e *stopEntry) { e.Stop.Command.Binding.ExecutionID = ledgerTestID })
		},
		"unknown field": func(t *testing.T, m *memory) {
			t.Helper()
			raw := bytes.Replace(m.data[child].data, []byte("{"), []byte(`{"unknown":1,`), 1)
			m.data[child] = cell{raw, digest.SHA256(raw)}
		},
	}
	for name, change := range damage {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, engine := openTestMemoryLedger(t)
			seedStop(t, store)
			reopened, _ := NewMemory().(*ledger)
			reopened.engine = engine
			if admitErr := reopened.AdmitRuntime(t.Context(), ledgerTestTarget, ledgerTestRun); admitErr != nil {
				t.Fatalf("undamaged journal = %v", admitErr)
			}
			change(t, engine)
			damaged, _ := NewMemory().(*ledger)
			damaged.engine = engine
			if admitErr := damaged.AdmitRuntime(t.Context(), ledgerTestTarget, ledgerTestRun); admitErr == nil {
				t.Fatal("damaged journal was admitted")
			}
		})
	}
}

func seedStop(t *testing.T, store interface {
	provider.AtomicStore
	provider.StopStore
}) int64 {
	t.Helper()
	epoch, err := store.AdmitExecutionGeneration(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.GrantEffect(t.Context(), testEffectAdmission(epoch, ledgerTestID)); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CommitStop(t.Context(), testStopAdmission("stop-1", 1)); err != nil {
		t.Fatal(err)
	}
	return epoch
}

func editCatalog(t *testing.T, m *memory, change func(*catalog)) {
	t.Helper()
	key := cellKey{metaFamily, metaID}
	var value catalog
	if err := json.Unmarshal(m.data[key].data, &value); err != nil {
		t.Fatal(err)
	}
	change(&value)
	putTestCell(t, m, key, value)
}

func editStop(t *testing.T, m *memory, key cellKey, change func(*stopEntry)) {
	t.Helper()
	var value stopEntry
	if err := json.Unmarshal(m.data[key].data, &value); err != nil {
		t.Fatal(err)
	}
	change(&value)
	putTestCell(t, m, key, value)
}

func putTestCell(t *testing.T, m *memory, key cellKey, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	m.data[key] = cell{raw, digest.SHA256(raw)}
}

// interruptedStorage fails one write inside each transaction.
type interruptedStorage struct {
	*memory

	remaining int
}

type interruptedCells struct {
	cells

	storage *interruptedStorage
}

var errInterrupted = errors.New("interrupted write")

func (s *interruptedStorage) transact(ctx context.Context, apply func(cells) error) error {
	return s.memory.transact(ctx, func(rows cells) error { return apply(interruptedCells{rows, s}) })
}

func (c interruptedCells) put(ctx context.Context, key cellKey, value cell) error {
	if c.storage.remaining == 0 {
		return errInterrupted
	}
	c.storage.remaining--
	return c.cells.put(ctx, key, value)
}

func TestStopAtomic(t *testing.T) {
	t.Parallel()
	// A stop writes its entry, its audit event and the catalog.
	for writes := range 3 {
		store, engine := openTestMemoryLedger(t)
		storage := &interruptedStorage{memory: engine, remaining: writes}
		store.engine = storage
		before := len(engine.data)
		if _, err := store.CommitStop(t.Context(), testStopAdmission("stop-1", 1)); !errors.Is(err, errInterrupted) {
			t.Fatalf("stop interrupted after %d writes = %v", writes, err)
		}
		if len(engine.data) != before {
			t.Fatalf("stop interrupted after %d writes left cells", writes)
		}
		storage.remaining = 3
		if _, err := store.CommitStop(t.Context(), testStopAdmission("stop-1", 1)); err != nil {
			t.Fatalf("retry after %d writes = %v", writes, err)
		}
		if events, err := store.ReadAudit(t.Context()); err != nil || len(events) != 1 {
			t.Fatalf("audit after retry = %v, %v", events, err)
		}
	}
}

func openStopSQLite(t *testing.T, path string) (*durableLedger, func()) {
	t.Helper()
	store, err := newSQLite(path, true, false)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := store.Acquire(t.Context(), ledgerTestTarget)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AdmitRuntime(t.Context(), ledgerTestTarget, ledgerTestRun); err != nil {
		t.Fatal(err)
	}
	return store, func() {
		t.Helper()
		if closeErr := errors.Join(store.Close(), lease.Close()); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
}

func TestStopRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, privateDirectory); err != nil {
		t.Fatal(err)
	}
	live, other := filepath.Join(root, "live"), filepath.Join(root, "other")
	reopened := filepath.Join(root, "reopened.sqlite3")
	plain, old, current, foreign := filepath.Join(root, "plain.sqlite3"), filepath.Join(root, "old.sqlite3"), filepath.Join(root, "current.sqlite3"), filepath.Join(root, "foreign.sqlite3")
	_, closeStore := openStopSQLite(t, live)
	closeStore()
	maintenance(t, 0, "backup", live, plain)
	store, closeStore := openStopSQLite(t, live)
	epoch := seedStop(t, store)
	closeStore()
	maintenance(t, 0, "backup", live, old)
	store, closeStore = openStopSQLite(t, live)
	if _, err := store.CommitStop(t.Context(), testStopAdmission("stop-2", 2)); err != nil {
		t.Fatal(err)
	}
	closeStore()
	maintenance(t, 0, "backup", live, reopened)
	store, closeStore = openStopSQLite(t, live)
	if _, err := store.AdmitExecutionGeneration(t.Context()); err != nil {
		t.Fatal(err)
	}
	closeStore()
	maintenance(t, 0, "backup", live, current)
	store, closeStore = openStopSQLite(t, other)
	seedStop(t, store)
	closeStore()
	maintenance(t, 0, "backup", other, foreign)

	for _, image := range []string{plain, old, reopened, foreign} {
		maintenance(t, 1, restoreVerb, image, live, "--replace")
	}
	maintenance(t, 0, restoreVerb, current, live, "--replace")
	store, closeStore = openStopSQLite(t, live)
	defer closeStore()
	view, err := store.LoadStop(t.Context(), ledgerTestRun)
	if err != nil || view.Stop == nil || view.Stop.Command.StopID != "stop-2" || !view.Protected {
		t.Fatalf("restored stop = %+v, %v", view, err)
	}
	if view.Epoch != epoch+1 {
		t.Fatalf("restored epoch = %d after %d", view.Epoch, epoch)
	}
	if _, err = store.GrantEffect(t.Context(), testEffectAdmission(view.Epoch, ledgerTestID)); !execution.IsEmergencyStop(err) {
		t.Fatalf("grant after restore = %v", err)
	}
}
