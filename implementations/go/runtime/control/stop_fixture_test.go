package control

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

var errSupervisor = errors.New("supervisor secret-token failure")

// testSupervisor is an in-memory enforcement boundary. It keeps its state when an owner reopens.
type testSupervisor struct {
	mu         sync.Mutex
	boundaries []string
	grants     []execution.EffectGrant
	contained  []execution.StopCommand
	stopped    []execution.StopCommand
	journal    string
	position   int64
	sequence   int64
	refuse     error
	verify     func(execution.Binding) error
	observe    func(execution.StopCommand, execution.StopObservation) (execution.StopObservation, error)
	onContain  func(context.Context)
	// The next grant calls each of these functions one time.
	onBoundaries, onAuthorize func()
	onStop                    func(context.Context)
}

func (s *testSupervisor) retain(bound execution.Binding) {
	s.journal, s.position = bound.JournalID, max(s.position, bound.Position)
}

func (s *testSupervisor) VerifyJournal(_ context.Context, root execution.Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.verify != nil {
		return s.verify(root)
	}
	if root.JournalID != s.journal || root.Position < s.position {
		return errSupervisor
	}
	s.retain(root)
	return nil
}

// once calls the function of one hook and removes the hook. The callback can use the supervisor.
func (s *testSupervisor) once(hook *func()) {
	s.mu.Lock()
	callback := *hook
	*hook = nil
	s.mu.Unlock()
	if callback != nil {
		callback()
	}
}

func (s *testSupervisor) Boundaries(context.Context, execution.Binding) ([]string, error) {
	s.once(&s.onBoundaries)
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.boundaries), nil
}

func (s *testSupervisor) AuthorizeEffect(_ context.Context, grant execution.EffectGrant) error {
	s.once(&s.onAuthorize)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse != nil {
		return s.refuse
	}
	s.retain(grant.Binding)
	s.grants = append(s.grants, grant)
	return nil
}

func (s *testSupervisor) Contain(ctx context.Context, command execution.StopCommand) error {
	s.mu.Lock()
	s.retain(command.Binding)
	s.contained = append(s.contained, command)
	callback := s.onContain
	s.mu.Unlock()
	if callback != nil {
		callback(ctx)
	}
	return nil
}

func (s *testSupervisor) Stop(ctx context.Context, command execution.StopCommand) error {
	s.mu.Lock()
	s.stopped = append(s.stopped, command)
	callback := s.onStop
	s.mu.Unlock()
	if callback != nil {
		callback(ctx)
	}
	return nil
}

func (s *testSupervisor) ObserveStop(_ context.Context, command execution.StopCommand) (execution.StopObservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sequence++
	now := testStartupClock()
	observation := execution.StopObservation{Command: command, Sequence: s.sequence, ObservedAt: now, ExpiresAt: now.Add(time.Second), Stopped: true}
	if s.observe != nil {
		return s.observe(command, observation)
	}
	return observation, nil
}

func (s *testSupervisor) counts() (grants, contained, stopped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.grants), len(s.contained), len(s.stopped)
}

// retainedLedger keeps its data when an owner closes.
type retainedLedger struct {
	provider.AtomicStore
	provider.StopStore

	admitted *sync.Once
}

// AdmitRuntime admits the first owner. A later owner finds the ledger as a restart finds a file.
func (l retainedLedger) AdmitRuntime(ctx context.Context, target, scope string) error {
	var err error
	l.admitted.Do(func() { err = l.AtomicStore.AdmitRuntime(ctx, target, scope) })
	return err
}

func (retainedLedger) Close() error { return nil }

func newRetainedLedger(t *testing.T) retainedLedger {
	t.Helper()
	ledger := store.NewMemory()
	journal, ok := ledger.(provider.StopStore)
	if !ok {
		t.Fatal("the memory ledger has no stop journal")
	}
	return retainedLedger{ledger, journal, new(sync.Once)}
}

// superviseFixture installs a stop journal and a supervisor on an open owner of another fixture.
func superviseFixture(t *testing.T, owner *runtimeOwner, supervisor execution.Supervisor) {
	t.Helper()
	ledger := newRetainedLedger(t)
	if err := ledger.AdmitRuntime(t.Context(), owner.targetRef(), owner.scope); err != nil {
		t.Fatal(err)
	}
	epoch, err := ledger.AdmitExecutionGeneration(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stops, err := newStopInstallation(ledger, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	stops.epoch = epoch
	owner.directory.stops = stops
}

func stopSupervision() Supervision {
	budgets := DefaultSupervision()
	budgets.EffectCapacity, budgets.ControlCapacity = 4, 4
	return budgets
}

// supervisedOwner opens a root owner on a memory ledger that supports the stop journal.
//
//nolint:ireturn // Tests use the public store interface.
func supervisedOwner(t *testing.T, supervisor execution.Supervisor) (*runtimeOwner, provider.AtomicStore) {
	t.Helper()
	// The first use loads the schemas. This work must not use the time limits of the owner.
	if _, err := contractOwner(); err != nil {
		t.Fatal(err)
	}
	ledger := store.NewMemory()
	return openStopOwner(t, ledger, supervisor), ledger
}

func openStopOwner(t *testing.T, ledger provider.AtomicStore, supervisor execution.Supervisor) *runtimeOwner {
	t.Helper()
	owner, err := newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{
		Store: ledger, Authority: startupAuthority{}, Clock: testStartupClock, Supervision: stopSupervision(),
	}, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func closeStopOwner(t *testing.T, owner *runtimeOwner) {
	t.Helper()
	if err := owner.Close(); err != nil {
		t.Error(err)
	}
}

func stopRequest(id, stop string, revision int64) StopRequest {
	return StopRequest{ExecutionID: id, StopID: stop, Revision: revision}
}

// submitStopEffect runs one native effect and gives its terminal state and diagnostic code.
func submitStopEffect(t *testing.T, owner *runtimeOwner, key string, apply applyEffect) (string, string, error) {
	t.Helper()
	commitment, err := owner.requestCommitment(string(Provisioning), map[string]any{"key": key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt, _, err := owner.submitEffect(t.Context(), startupIdentity("operator"), effectRequest{
		kind: string(Provisioning), key: key, commitment: commitment, apply: apply,
	})
	if err != nil {
		return "", "", err
	}
	id, _ := receipt.OperationId.Value()
	state, code := operationOutcome(t, owner, id)
	return state, code, nil
}

// runStopChild runs one delegated child of an active operation.
func runStopChild(t *testing.T, owner *runtimeOwner, parent, key string, apply applyEffect) (string, error) {
	t.Helper()
	commitment, err := owner.requestCommitment(string(Provisioning), map[string]any{"child": key}, nil)
	if err != nil {
		return "", err
	}
	claim, err := owner.bindClaim(startupIdentity("operator"), string(Provisioning), key, commitment)
	if err != nil {
		return "", err
	}
	claim.scope.ParentOperationID = &parent
	candidate, err := owner.newClaim(claim, stateRunning)
	if err != nil {
		return "", err
	}
	request := effectRequest{kind: string(Provisioning), key: key, commitment: commitment, parentOperationID: &parent, apply: apply}
	record, baseline, _, err := owner.claimEffect(t.Context(), candidate, &request)
	if err != nil {
		return "", err
	}
	outcome := owner.executeClaimedEffect(t.Context(), baseline.Snapshot, record, request)
	outcome.applied = nil
	owner.mutation.Lock()
	defer owner.mutation.Unlock()
	current, err := owner.loadSnapshot(t.Context())
	if err == nil {
		_, err = owner.commit(t.Context(), current, record, outcome)
	}
	return outcome.state, err
}

func unchangedEffect(_ context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
	return runtimecontract.ApplyResult{Success: true, Snapshot: snapshot}, nil
}

func operationOutcome(t *testing.T, owner *runtimeOwner, id string) (string, string) {
	t.Helper()
	records, err := owner.store.LoadRecords(t.Context())
	if err != nil || records[id] == nil {
		t.Fatalf("operation %q = %v", id, err)
	}
	status := records[id].Status()
	state, _ := status.State.Value()
	return string(state), firstDiagnosticCode(t, status)
}

func firstDiagnosticCode(t *testing.T, status binding.OperationStatusV1) string {
	t.Helper()
	var diagnostics []portableDiagnostic
	if err := encodeTo(status.Diagnostics, &diagnostics); err != nil {
		t.Fatal(err)
	}
	if len(diagnostics) == 0 {
		return ""
	}
	return diagnostics[0].Code
}

func commitmentText(value any) (string, error) {
	raw, err := json.Marshal(value)
	return string(raw), err
}
