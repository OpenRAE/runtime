package store

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strconv"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

type transactionFailure struct {
	storage

	failAt, calls int
}

type transactionFailureCells struct {
	cells

	failure *transactionFailure
}

var errTransactionFixture = errors.New("transaction I/O unavailable")

func (failure *transactionFailure) next() error {
	failure.calls++
	if failure.calls == failure.failAt {
		return errTransactionFixture
	}
	return nil
}

func (failure *transactionFailure) transact(ctx context.Context, apply func(cells) error) error {
	return failure.storage.transact(ctx, func(rows cells) error {
		return apply(transactionFailureCells{cells: rows, failure: failure})
	})
}

func (rows transactionFailureCells) get(ctx context.Context, key cellKey) (cell, bool, error) {
	if err := rows.failure.next(); err != nil {
		return cell{}, false, err
	}
	return rows.cells.get(ctx, key)
}

func (rows transactionFailureCells) put(ctx context.Context, key cellKey, value cell) error {
	if err := rows.failure.next(); err != nil {
		return err
	}
	return rows.cells.put(ctx, key, value)
}

func (rows transactionFailureCells) scan(ctx context.Context, family string, visit func(string, cell) error) error {
	if err := rows.failure.next(); err != nil {
		return err
	}
	return rows.cells.scan(ctx, family, visit)
}

func (rows transactionFailureCells) deleteRange(ctx context.Context, family, first, end string) (int64, error) {
	if err := rows.failure.next(); err != nil {
		return 0, err
	}
	return rows.cells.deleteRange(ctx, family, first, end)
}

func TestLedgerOperationsPreserveTheCommittedCutAtEveryIOFailure(t *testing.T) {
	for _, operation := range []struct {
		name string
		use  func(*testing.T, *ledger) error
	}{
		{"snapshot read", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.LoadSnapshot(t.Context())
			return err
		}},
		{"snapshot write", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.SaveSnapshot(t.Context(), binding.RuntimeSnapshotV1{}, 0)
			return err
		}},
		{"record read", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.LoadRecords(t.Context())
			return err
		}},
		{"record write", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			return ledger.SaveRecord(t.Context(), ledgerTestRecord(t, ledgerTestRun, "succeeded", "transaction"))
		}},
		{"claim replay", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.ClaimRecord(t.Context(), ledgerTestRecord(t, ledgerTestRun, "running", "transaction"), provider.ClaimOptions{})
			return err
		}},
		{"idempotency read", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			record := ledgerTestRecord(t, ledgerTestRun, "running", "transaction")
			scope := record.AdmissionContext()
			_, err := ledger.FindByIdempotency(t.Context(), "transaction", &scope)
			return err
		}},
		{"audit read", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.ReadAudit(t.Context())
			return err
		}},
		{"audit write", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			return ledger.AppendAudit(t.Context(), ledgerTestAudit())
		}},
		{"decisions read", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.LoadRuntimeDecisions(t.Context())
			return err
		}},
		{"generation admission", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.AdmitExecutionGeneration(t.Context())
			return err
		}},
		{"admission read", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.EffectAdmissionStopped(t.Context())
			return err
		}},
		{"admission stop", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			return ledger.StopEffectAdmission(t.Context(), ledgerTestAudit())
		}},
		{"operation changes", func(t *testing.T, ledger *ledger) error {
			t.Helper()
			_, err := ledger.LoadOperationChanges(t.Context(), nil)
			return err
		}},
	} {
		t.Run(operation.name, func(t *testing.T) {
			checkTransactionFailures(t, operation.use)
		})
	}
}

func checkTransactionFailures(t *testing.T, use func(*testing.T, *ledger) error) {
	t.Helper()
	const limit = 100
	for failAt := 1; failAt <= limit; failAt++ {
		finished := false
		t.Run(strconv.Itoa(failAt), func(t *testing.T) {
			ledger, engine := openTestMemoryLedger(t)
			expectStoreError(t, ledger.SaveRecord(t.Context(), ledgerTestRecord(t, ledgerTestRun, "running", "transaction")), nil)
			expectStoreError(t, ledger.AppendAudit(t.Context(), ledgerTestAudit()), nil)
			before := maps.Clone(engine.data)
			failure := &transactionFailure{storage: engine, failAt: failAt}
			ledger.engine = failure
			err := use(t, ledger)
			ledger.engine = engine
			if failure.calls < failAt {
				expectStoreError(t, err, nil)
				finished = true
				return
			}
			expectStoreError(t, err, errTransactionFixture)
			if !maps.EqualFunc(engine.data, before, func(left, right cell) bool {
				return left.hash == right.hash && bytes.Equal(left.data, right.data)
			}) {
				t.Fatal("an unsuccessful transaction changed the committed ledger")
			}
		})
		if t.Failed() || finished {
			return
		}
	}
	t.Fatal("transaction fixture exceeded its operation limit")
}
