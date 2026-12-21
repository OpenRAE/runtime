package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

type closingFailureStorage struct {
	storage

	err error
}

func (s *closingFailureStorage) close() error { return s.err }

func TestLedgerCloseFailuresKeepOwnershipRecoverable(t *testing.T) {
	closeErr := errors.New("synthetic close failure")
	engine := &closingFailureStorage{err: closeErr}
	store := newLedger(provider.LedgerIdentity{}, true)
	store.engine = engine
	if err := store.Close(); !errors.Is(err, closeErr) || store.closed {
		t.Fatal("failed engine close released the ledger", err)
	}
	engine.err = nil
	if err := store.Close(); err != nil || !store.closed {
		t.Fatal("ledger close could not be retried", err)
	}
	admissionErr := errors.New("synthetic admission failure")
	engine = &closingFailureStorage{err: closeErr}
	store = newLedger(provider.LedgerIdentity{}, true)
	store.engine = engine
	store.open = func(context.Context) (storage, error) {
		t.Fatal("failed admission unexpectedly reopened its engine")
		return nil, errUnavailableStore
	}
	err := store.releaseFailedAdmission(admissionErr)
	if !errors.Is(err, admissionErr) || !errors.Is(err, closeErr) || store.engine != engine {
		t.Fatal("failed admission lost a cause or its unreleased engine", err)
	}
}

func TestLeaseCloseFailuresDoNotReleaseTheOwner(t *testing.T) {
	closeErr := errors.New("synthetic close failure")
	engine := &closingFailureStorage{err: closeErr}
	store := &durableLedger{ledger: newLedger(provider.LedgerIdentity{}, true)}
	store.engine = engine
	resourceErr := closeErr
	lease := &ownerLease{store: store, resources: &leaseResources{close: func() error { return resourceErr }}}
	store.lease = lease
	if err := lease.Close(); !errors.Is(err, closeErr) || lease.Closed() || store.closed {
		t.Fatal("engine close failure released ownership", err)
	}
	engine.err = nil
	if err := lease.Close(); !errors.Is(err, closeErr) || lease.Closed() || store.closed {
		t.Fatal("resource close failure released ownership", err)
	}
	resourceErr = nil
	if err := lease.Close(); err != nil || !lease.Closed() || !store.closed {
		t.Fatal("lease close could not be retried", err)
	}
}

func TestRuntimeAdmissionRequiresAnAvailableCurrentOwner(t *testing.T) {
	store := newLedger(provider.LedgerIdentity{}, true)
	expectStoreError(t, store.AdmitRuntime(t.Context(), ledgerTestTarget, "run:default"), errOwnerRequired)
	store.checkOwner = func(context.Context) error { return errOwnerLost }
	expectStoreError(t, store.AdmitRuntime(t.Context(), ledgerTestTarget, "run:default"), errOwnerLost)
	durable := &durableLedger{ledger: newLedger(provider.LedgerIdentity{}, true)}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := durable.Acquire(ctx, ledgerTestTarget)
	expectStoreError(t, err, context.Canceled)
	expectStoreError(t, durable.AdmitRuntime(ctx, ledgerTestTarget, "run:default"), context.Canceled)
}

func TestClosedSQLConnectionCannotStartATransaction(t *testing.T) {
	directory := t.TempDir()
	seedCut(t, directory, 1)
	engine, err := openSQLite(t.Context(), filepath.Join(directory, databaseName), "rw")
	expectStoreError(t, err, nil)
	t.Cleanup(func() { expectStoreError(t, engine.close(), nil) })
	expectStoreError(t, engine.connection.Close(), nil)
	err = engine.transact(t.Context(), func(cells) error {
		t.Fatal("unavailable connection entered a ledger transaction")
		return nil
	})
	expectStoreError(t, err, errUnavailableStore)
}
