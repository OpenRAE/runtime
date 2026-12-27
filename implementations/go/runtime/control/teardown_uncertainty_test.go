package control

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/rae/implementations/go/contract/diagnostic"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/rae/implementations/go/processor/planning"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const unobservableEffectCode = "runtime.control-plane.backend-effect-unobservable"

// teardownFixture has live resources and the plan that deletes them.
type teardownFixture struct {
	owner    *runtimeOwner
	store    *startupStore
	deletion planning.ExecutionPlan
}

func provisionedTeardown(t *testing.T) teardownFixture {
	t.Helper()
	owner, store, plan := plannerRuntimeSource(t, networkOnlyScenario)
	if state, codes := submitProvisioning(t, owner, store, plan); state != stateSucceeded {
		t.Fatalf("provisioning settled in %q with %q", state, codes)
	}
	accepted := store.snapshot.Snapshot
	deletion := teardownPlan(t, owner, planning.Options{Snapshot: &accepted, RealizationEnvelope: plan.Context().RealizationEnvelope})
	return teardownFixture{owner, store, deletion}
}

func TestRuntimeMarksDeletionsWithoutAnAdmittedResult(t *testing.T) {
	invalid := "runtime.control-plane." + backendEffectResultInvalidCode
	for name, row := range map[string]struct {
		alter func(*runtimecontract.ApplyResult) error
		code  string
	}{
		"lost result": {func(*runtimecontract.ApplyResult) error { return errors.New("the fixture lost the result") }, unobservableEffectCode},
		"invalid contract": {func(out *runtimecontract.ApplyResult) error {
			return setField(&out.Snapshot.SchemaVersion, "runtime-snapshot/v0")
		}, invalid},
		"change without authority": {func(out *runtimecontract.ApplyResult) error {
			return setField(&out.Snapshot.Metadata, map[string]string{"owner": "backend"})
		}, invalid},
		"unreported deletion": {func(out *runtimecontract.ApplyResult) error {
			out.ChangedAddresses = nil
			return nil
		}, invalid},
	} {
		t.Run(name, func(t *testing.T) {
			run := provisionedTeardown(t)
			owner, store, deletion := run.owner, run.store, run.deletion
			accepted := store.snapshot
			owner.target.components.Provisioner = planResultProvisioner{owner.target.components.Provisioner, row.alter}
			state, codes := submitProvisioning(t, owner, store, deletion)
			if state != stateIndeterminate || !slices.Contains(codes, row.code) {
				t.Fatalf("the teardown settled in %q with %q", state, codes)
			}
			if store.snapshot.Revision != accepted.Revision+1 || !sameCarrier(store.snapshot.Snapshot, withIndeterminateEntries(t, accepted.Snapshot)) {
				t.Fatal("the snapshot does not record the planned deletions as indeterminate")
			}
		})
	}
}

func TestProviderMarksDeletionsWithoutVerifiedEffects(t *testing.T) {
	run := provisionedTeardown(t)
	owner, store, deletion := run.owner, run.store, run.deletion
	accepted := store.snapshot.Snapshot
	proposal := runtimecontract.ApplyResult{Snapshot: accepted}
	owner.evidence, owner.generation = residualProviderEvidence{proposal: proposal}, 1
	installProviderResultBackend(t, owner, store, false).observedOutcome = providerResidualOutcome(t, proposal)
	record := submitProviderTeardown(t, owner, store, deletion.Provisioning())
	assertUnobservableTeardown(t, store, record, accepted)
}

func TestWorkerDeadlineMarksDeletionsOfAConsumedGrant(t *testing.T) {
	run := provisionedTeardown(t)
	accepted := run.store.snapshot.Snapshot
	pending := startWorkerTeardown(t, run)
	consumeWorkerTeardown(t, run, pending)
	if err := run.owner.expireProviderDelivery(t.Context(), pending); err != nil {
		t.Fatal(err)
	}
	id, _ := pending.claim.Receipt().OperationId.Value()
	assertUnobservableTeardown(t, run.store, run.store.records[id], accepted)
}

func startWorkerTeardown(t *testing.T, run teardownFixture) providerDelivery {
	t.Helper()
	dispatcher := &workerDispatcher{}
	run.owner.adapter = &workerDeadlineAdapter{Adapter: run.owner.adapter}
	run.owner.distributed, run.owner.workerID = dispatcher, dispatcher.WorkerIdentity()
	run.owner.evidence, run.owner.generation = providerExecutionEvidence{}, 1
	installProviderResultBackend(t, run.owner, run.store, false)
	record := submitProviderTeardown(t, run.owner, run.store, run.deletion.Provisioning())
	id, _ := record.Receipt().OperationId.Value()
	value, _ := run.owner.deliveries.Load(id)
	pending, ok := value.(providerDelivery)
	if !ok {
		t.Fatal("the teardown has no pending delivery")
	}
	t.Cleanup(func() {
		if err := run.owner.expireProviderDelivery(context.Background(), pending); err != nil {
			t.Error(err)
		}
	})
	return pending
}

func consumeWorkerTeardown(t *testing.T, run teardownFixture, pending providerDelivery) {
	t.Helper()
	response := provider.OperationData(pending.claim).Invocation.Responses[0]
	consumed, err := run.owner.consumeProviderClaim(t.Context(), pending.attempt, pending.claim, response)
	if err != nil || !consumed {
		t.Fatalf("the worker did not consume the grant: %v", err)
	}
}

//nolint:ireturn // Store records use the provider-owned sealed interface.
func submitProviderTeardown(t *testing.T, owner *runtimeOwner, store *startupStore, deletion binding.ProvisioningPlanV1) provider.OperationRecord {
	t.Helper()
	intent, err := owner.requestCommitment(provisioningDomain, deletion, nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := owner.submitProviderEffect(t.Context(), startupIdentity("operator"),
		effectRequest{kind: provisioningDomain, key: "provider-teardown", commitment: intent, plan: deletion})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := receipt.OperationId.Value()
	if store.records[id] == nil {
		t.Fatal("the teardown has no record")
	}
	return store.records[id]
}

func assertUnobservableTeardown(t *testing.T, store *startupStore, record provider.OperationRecord, accepted binding.RuntimeSnapshotV1) {
	t.Helper()
	state, _ := record.Status().State.Value()
	diagnostics, _ := record.Status().Diagnostics.Value()
	if string(state) != stateIndeterminate || len(diagnostics) == 0 {
		t.Fatalf("the teardown settled in %q", state)
	}
	if code, _ := diagnostics[0].Code.Value(); code != unobservableEffectCode || !provider.OperationData(record).Invocation.Reserved {
		t.Fatalf("the teardown reported %q or released its reservation", code)
	}
	if !sameCarrier(store.snapshot.Snapshot, withIndeterminateEntries(t, accepted)) {
		t.Fatal("the snapshot does not record the planned deletions as indeterminate")
	}
}

func TestRuntimeMarksDeletionsWhenTheInventoryReportFails(t *testing.T) {
	run := provisionedTeardown(t)
	store, deletion := run.store, run.deletion
	accepted := store.snapshot.Snapshot
	effect := effectRequest{plan: deletion.Provisioning(), materialization: &materializationPhase{inventory: true}}
	out := effect.failedMaterialization(accepted, runtimecontract.ApplyResult{Success: true})
	if out.state != stateFailed || out.applied == nil || !sameCarrier(out.applied.Snapshot, withIndeterminateEntries(t, accepted)) {
		t.Fatalf("the failed report settled in %q without the indeterminate deletions", out.state)
	}
}

// teardownRecord gives a running claim that keeps the planned deletions of the effect.
//
//nolint:ireturn // Store records use the provider-owned sealed interface.
func teardownRecord(t *testing.T, effect effectRequest) provider.OperationRecord {
	t.Helper()
	record, err := effect.withPlannedDeletions(pendingStore(t, stateRunning).records[interruptedID])
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func settleTeardown(t *testing.T, previous binding.RuntimeSnapshotV1, effect effectRequest, outcome settlement) settlement {
	t.Helper()
	settled, err := recordUncertainDeletions(previous, teardownRecord(t, effect), outcome)
	if err != nil {
		t.Fatal(err)
	}
	return settled
}

// interruptedStore copies the durable state at the moment of an interruption.
func interruptedStore(store *startupStore) *startupStore {
	return &startupStore{snapshot: store.snapshot, records: maps.Clone(store.records), target: store.target, run: store.run, acknowledge: true}
}

func reopenInterruptedStore(t *testing.T, name string, store *startupStore) {
	t.Helper()
	owner, err := newRuntimeOwner(t.Context(), &runtimeTarget{name: name},
		Options{Profile: profile.P1, Store: store, Lease: &ownerLease{}, Authority: startupAuthority{}, Clock: testStartupClock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := owner.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func pendingRecordID(t *testing.T, store *startupStore) string {
	t.Helper()
	for id, record := range store.records {
		if state, _ := record.Status().State.Value(); state == stateRunning || state == stateAccepted {
			return id
		}
	}
	t.Fatal("the interrupted store has no pending operation")
	return ""
}

func TestRuntimeRecoveryMarksDeletionsOfAnInterruptedTeardown(t *testing.T) {
	run := provisionedTeardown(t)
	accepted := run.store.snapshot
	var interrupted *startupStore
	run.owner.target.components.Provisioner = planResultProvisioner{run.owner.target.components.Provisioner, func(*runtimecontract.ApplyResult) error {
		// The backend deleted the resources, and the runtime has no result yet.
		interrupted = interruptedStore(run.store)
		return nil
	}}
	if state, codes := submitProvisioning(t, run.owner, run.store, run.deletion); state != stateSucceeded || interrupted == nil {
		t.Fatalf("the teardown settled in %q with %q", state, codes)
	}
	id := pendingRecordID(t, interrupted)
	reopenInterruptedStore(t, run.owner.target.name, interrupted)
	state, _ := interrupted.records[id].Status().State.Value()
	if state != stateIndeterminate || interrupted.snapshot.Revision != accepted.Revision+1 ||
		!sameCarrier(interrupted.snapshot.Snapshot, withIndeterminateEntries(t, accepted.Snapshot)) {
		t.Fatalf("recovery settled the teardown in %q without the indeterminate deletions", state)
	}
}

func TestRuntimeRecoveryMarksDeletionsOnlyAfterProviderConsumption(t *testing.T) {
	for _, consumed := range []bool{false, true} {
		t.Run(map[bool]string{false: "reserved", true: "consumed"}[consumed], func(t *testing.T) {
			run := provisionedTeardown(t)
			pending := startWorkerTeardown(t, run)
			if consumed {
				consumeWorkerTeardown(t, run, pending)
			}
			interrupted := interruptedStore(run.store)
			id := pendingRecordID(t, interrupted)
			accepted := interrupted.snapshot
			reopenInterruptedStore(t, run.owner.target.name, interrupted)
			state, _ := interrupted.records[id].Status().State.Value()
			if consumed {
				if state != stateIndeterminate || !sameCarrier(interrupted.snapshot.Snapshot, withIndeterminateEntries(t, accepted.Snapshot)) {
					t.Fatalf("recovery settled the teardown in %q without the indeterminate deletions", state)
				}
			} else if state != stateCancelled || !sameWire(interrupted.snapshot, accepted) {
				t.Fatalf("recovery of a teardown without dispatch settled in %q and changed the snapshot", state)
			}
		})
	}
}

func TestRuntimeRefusesPreparationThatChangesTheRecordedDeletions(t *testing.T) {
	run := provisionedTeardown(t)
	effects := 0
	effect := effectRequest{plan: run.deletion.Provisioning(), apply: func(context.Context, binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		effects++
		return runtimecontract.ApplyResult{}, nil
	}}
	record := pendingStore(t, stateRunning).records[interruptedID]
	if out := run.owner.executeClaimedEffect(t.Context(), run.store.snapshot.Snapshot, record, effect); out.state != stateFailed || effects != 0 {
		t.Fatalf("the teardown settled in %q after %d effects", out.state, effects)
	}
}

func TestRuntimeDoesNotMarkDeletionsBeforeDispatch(t *testing.T) {
	run := provisionedTeardown(t)
	owner, store, deletion := run.owner, run.store, run.deletion
	effect := effectRequest{plan: deletion.Provisioning(), validate: func(context.Context) ([]diagnostic.Diagnostic, error) {
		return nil, invalidCommand()
	}}
	if out := owner.executeEffect(t.Context(), store.snapshot.Snapshot, effect); out.state != stateFailed || out.applied != nil {
		t.Fatalf("the teardown settled in %q with a snapshot change", out.state)
	}
}

func TestRuntimeCommitRefusesToLoseAnIndeterminateEntry(t *testing.T) {
	owner, store := emptyOwner(t)
	store.snapshot.Snapshot = uncertainTestSnapshot(t, stateIndeterminate)
	before := store.snapshot
	for _, status := range []string{"applied", ""} {
		applied := &runtimecontract.ApplyResult{Success: true, Snapshot: uncertainTestSnapshot(t, status), ChangedAddresses: []string{uncertainAddress}}
		if _, err := owner.commit(t.Context(), before, nil, settlement{state: stateSucceeded, applied: applied}); err == nil || !sameWire(store.snapshot, before) {
			t.Errorf("the commit replaced the indeterminate entry with status %q: %v", status, err)
		}
		if err := owner.checkUncertainEntries(before.Snapshot, settlement{applied: applied, established: []string{uncertainAddress}}); err != nil {
			t.Errorf("the commit refused an established entry with status %q: %v", status, err)
		}
	}
}
