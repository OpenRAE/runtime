package control

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

// A grant that arrives after the stop and its evidence cannot start work.
func TestStopDelayedGrant(t *testing.T) {
	limits := stopSupervision()
	limits.Admission, limits.Observation, limits.Commit = time.Minute, time.Minute, time.Minute
	boundary := newProcessBoundary()
	owner, err := newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{
		Store: store.NewMemory(), Authority: startupAuthority{}, Supervision: limits,
	}, boundary)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStopOwner(t, owner)
	started := 0
	work := func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		started++
		return unchangedEffect(ctx, snapshot)
	}
	var early execution.EffectGrant
	if _, _, err = submitStopEffect(t, owner, "early", func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		early = execution.EffectGrants(ctx)[0]
		return work(ctx, snapshot)
	}); err != nil {
		t.Fatal(err)
	}
	request := stopRequest(owner.scope, "stop-1", 1)
	boundary.onAuthorize = func() {
		mustStop(t, owner, request)
		expectStopStatus(t, owner, request, StopStopped)
	}
	if state, code, submitErr := submitStopEffect(t, owner, "delayed", work); submitErr != nil || state != stateCancelled || code != emergencyStopCode || started != 1 {
		t.Errorf("delayed grant = %s, %s, %v with %d starts", state, code, submitErr, started)
	}
	// A replaced owner can send its grant again. The supervisor must refuse it without the ledger.
	if len(early.Ancestors) == 0 || early.Ancestors[0] != owner.scope || boundary.AuthorizeEffect(t.Context(), early) == nil {
		t.Errorf("the supervisor accepted a covered grant: %+v", early)
	}
	expectStopStatus(t, owner, request, StopStopped)
}

// The runtime does not start work if a stop commits during the installation, also if the supervisor accepts the grant.
func TestStopDuringInstallation(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	supervisor.onAuthorize = func() { mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1)) }
	started := false
	state, code, err := submitStopEffect(t, owner, "racing", func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		started = true
		return unchangedEffect(ctx, snapshot)
	})
	if err != nil || started || state != stateCancelled || code != emergencyStopCode {
		t.Errorf("work after the stop = %v, %s, %s, %v", started, state, code, err)
	}
}

// refusingEvidence is a journal that cannot write evidence.
type refusingEvidence struct{ provider.StopStore }

func (refusingEvidence) CommitStopEvidence(context.Context, execution.StopObservation) error {
	return errors.New("synthetic evidence outage")
}

func TestStopEvidenceWrite(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	expectStopStatus(t, owner, request, StopStopped)
	journal := owner.directory.stops.store
	supervisor.observe = func(_ execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
		o.Stopped = false
		return o, nil
	}
	owner.directory.stops.store = refusingEvidence{journal}
	if status, err := EmergencyStatus(t.Context(), owner, stopOperator, request); err == nil {
		t.Errorf("status without the newer evidence = %q", status)
	}
	// The next observation also fails. The older evidence is still in its time limit.
	observe := supervisor.observe
	supervisor.observe = func(_ execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
		return o, errSupervisor
	}
	if status, err := EmergencyStatus(t.Context(), owner, stopOperator, request); err == nil {
		t.Errorf("later status with contradicted evidence = %q", status)
	}
	supervisor.observe = observe
	owner.directory.stops.store = journal
	expectStopStatus(t, owner, request, StopPending)
}

// A boundary that restarts its sequence can still report active work.
func TestStopSequenceRestart(t *testing.T) {
	for name, back := range map[string]int64{"equal sequence": 0, "lower sequence": 1} {
		t.Run(name, func(t *testing.T) {
			supervisor := &testSupervisor{boundaries: []string{"native"}}
			owner, _ := supervisedOwner(t, supervisor)
			defer closeStopOwner(t, owner)
			now := testStartupClock()
			owner.clock = func() time.Time { return now }
			request := stopRequest(owner.scope, "stop-1", 1)
			mustStop(t, owner, request)
			var sequence int64 = 5
			stopped := true
			supervisor.observe = func(_ execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
				o.Sequence, o.Stopped, o.ObservedAt = sequence, stopped, now
				return o, nil
			}
			expectStopStatus(t, owner, request, StopStopped)
			expectStopStatus(t, owner, request, StopStopped)
			now = now.Add(time.Millisecond)
			sequence, stopped = sequence-back, false
			if status, err := EmergencyStatus(t.Context(), owner, stopOperator, request); err == nil {
				t.Errorf("status after the restart = %q", status)
			}
			sequence = 6
			expectStopStatus(t, owner, request, StopPending)
			sequence, stopped = 7, true
			expectStopStatus(t, owner, request, StopStopped)
		})
	}
}

func TestStopManyBoundaries(t *testing.T) {
	supervisor := &testSupervisor{}
	for i := range 40 {
		supervisor.boundaries = append(supervisor.boundaries, "boundary-"+string(rune('0'+i/10))+string(rune('0'+i%10)))
	}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	owner.supervision.Observation = 30 * time.Second
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	expectStopStatus(t, owner, request, StopStopped)
}

func TestStopLostBoundaries(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	expectStopStatus(t, owner, request, StopStopped)
	_, before, _ := supervisor.counts()
	supervisor.boundaries = nil
	expectStopStatus(t, owner, request, StopUnsupported)
	if _, after, _ := supervisor.counts(); after != before+1 {
		t.Errorf("the retained boundary got %d commands", after-before)
	}
	supervisor.boundaries = []string{"native"}
	expectStopStatus(t, owner, request, StopStopped)
}

func TestStopInterrupted(t *testing.T) {
	ledger := newRetainedLedger(t)
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	first := openStopOwner(t, ledger, supervisor)
	if _, _, err := submitStopEffect(t, first, "before", unchangedEffect); err != nil {
		t.Fatal(err)
	}
	// The owner ends after the first commit and before the discovery.
	if _, err := first.commitStop(t.Context(), provider.StopAdmission{
		Record: provider.StopRecord{ActorID: "operator", Scopes: []string{operatorScope}, RecordedAt: testStartupClock(), Command: execution.StopCommand{
			Binding: first.executionBinding([]string{first.scope}, first.scope), StopID: "stop-1", Revision: 1, Cause: execution.EmergencyStop}},
		Ancestors: []string{}, Audit: provider.AuditEvent{Timestamp: referenceTimestamp(testStartupClock()), Action: emergencyStopAction,
			Identity: "operator", Target: first.targetRef(), Allowed: true, Details: singleCount()},
	}); err != nil {
		t.Fatal(err)
	}
	closeStopOwner(t, first)
	supervisor.boundaries = []string{"detached", "native"}
	second := openStopOwner(t, ledger, supervisor)
	defer closeStopOwner(t, second)
	for _, commands := range [][]execution.StopCommand{supervisor.contained, supervisor.stopped} {
		var reached []string
		for _, command := range commands {
			if command.Binding.Epoch != second.generation || command.StopID != "stop-1" {
				t.Errorf("recovery command = %+v", command)
			}
			reached = append(reached, command.Boundary)
		}
		slices.Sort(reached)
		if !slices.Equal(reached, supervisor.boundaries) {
			t.Errorf("recovery reached %v", reached)
		}
	}
}

// blockedDelivery is a supervisor with one known boundary that does not answer a command.
type blockedDelivery struct{ *testSupervisor }

func (s blockedDelivery) Contain(ctx context.Context, command execution.StopCommand) error {
	if command.Boundary == "native" {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.testSupervisor.Contain(ctx, command)
}

func TestStopBlockedRecovery(t *testing.T) {
	path := t.TempDir()
	must := requireOwner(t)
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	first := must(openRunRoot(t, path, "run:default", supervisor))
	mustStop(t, first, stopRequest(first.scope, "stop-1", 1))
	closeStopOwner(t, first)
	supervisor.boundaries = []string{"detached", "native"}
	options := openRunFile(t, path, "run:default")
	options.Supervision.Execution, options.Supervision.Admission = 2*time.Second, 2*time.Second
	second := must(newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, options, blockedDelivery{supervisor}))
	defer closeStopOwner(t, second)
	if !slices.ContainsFunc(supervisor.contained, func(c execution.StopCommand) bool {
		return c.Boundary == "detached" && c.Binding.Epoch == second.generation
	}) {
		t.Errorf("the new boundary got no command: %+v", supervisor.contained)
	}
}

// stopWorker is a worker of a supervised owner with one consumed invocation.
type stopWorker struct {
	owner     *runtimeOwner
	identity  Identity
	authority execution.WorkerAuthority
	reference execution.EngineReference
}

func claimedStopWorker(t *testing.T, supervisor *testSupervisor, claim func(*runtimeOwner, func() error) error) stopWorker {
	t.Helper()
	owner, ledger := emptyOwner(t)
	dispatcher := &workerDispatcher{}
	owner.distributed, owner.workerID = dispatcher, dispatcher.WorkerIdentity()
	owner.evidence, owner.generation = providerExecutionEvidence{}, 1
	native := installProviderResultBackend(t, owner, ledger, false)
	superviseFixture(t, owner, supervisor)
	receipt, err := owner.submitProviderEffect(t.Context(), startupIdentity("operator"), workerEffectFixture())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := receipt.OperationId.Value()
	cleanupWorkerDelivery(t, owner, id)
	identity := sequenceWorker(dispatcher.WorkerIdentity())
	worker, err := owner.WorkerAuthority(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	request, err := worker.Request(t.Context(), dispatcher.admitted.Reference)
	if err != nil {
		t.Fatal(err)
	}
	willing, err := native.CheckOperation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err = claim(owner, func() error {
		_, claimErr := worker.Claim(t.Context(), dispatcher.admitted.Reference, native.caps, willing)
		return claimErr
	}); err != nil {
		t.Fatal(err)
	}
	return stopWorker{owner, identity, worker, dispatcher.admitted.Reference}
}

func claimOnce(_ *runtimeOwner, claim func() error) error { return claim() }

func TestStopSuppliedControl(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	claimed := claimedStopWorker(t, supervisor, claimOnce)
	owner, identity, worker, reference := claimed.owner, claimed.identity, claimed.authority, claimed.reference
	request, err := worker.Request(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	deliver := func(id string, action SupervisionAction) (execution.ControlDeliveryGrant, error) {
		command, controlErr := owner.newSupervisionControl(identity, supervisionProposal{id: id, action: action}, request)
		if controlErr != nil {
			t.Fatal(controlErr)
		}
		return RecordWorkerObservation(t.Context(), owner, identity, command)
	}
	if grant, deliverErr := deliver("granted", Reconcile); deliverErr != nil || grant.Effect.GrantID == "" || grant.Effect.Binding.ExecutionID != reference.OperationID {
		t.Fatalf("reconciliation before the stop = %+v, %v", grant.Effect, deliverErr)
	}
	supervisor.onAuthorize = func() { mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1)) }
	for _, id := range []string{"racing", "after"} {
		if _, deliverErr := deliver(id, Reconcile); !execution.IsEmergencyStop(deliverErr) {
			t.Errorf("%s reconciliation = %v", id, deliverErr)
		}
	}
	records, err := owner.store.LoadRecords(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if delivered := provider.OperationData(records[reference.OperationID]).Invocation.Delivered; !slices.Equal(delivered, []string{"granted"}) {
		t.Errorf("delivered controls = %v", delivered)
	}
	if grant, deliverErr := deliver("observed", Observe); deliverErr != nil || grant.Effect.GrantID != "" {
		t.Errorf("observation after the stop = %+v, %v", grant.Effect, deliverErr)
	}
}

func TestStopPendingControl(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	claimed := claimedStopWorker(t, supervisor, claimOnce)
	owner, worker, reference := claimed.owner, claimed.authority, claimed.reference
	for _, id := range []string{"granted", "pending"} {
		if _, err := owner.SuperviseOperation(t.Context(), startupIdentity("supervisor"), SupervisionRequest{
			OperationID: reference.OperationID, ControlID: id, Action: Reconcile}); err != nil {
			t.Fatal(err)
		}
	}
	if grant, err := worker.ClaimControl(t.Context(), reference, "granted"); err != nil || grant.Effect.GrantID == "" {
		t.Fatalf("control before the stop = %+v, %v", grant.Effect, err)
	}
	mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1))
	if _, err := worker.ClaimControl(t.Context(), reference, "pending"); !execution.IsEmergencyStop(err) {
		t.Errorf("control that was pending at the stop = %v", err)
	}
}

// The second claim reads the accepted invocation. The first claim and the stop then occur before its grant.
func TestStopDuplicateClaim(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	claimed := claimedStopWorker(t, supervisor, func(owner *runtimeOwner, claim func() error) error {
		var first error
		supervisor.onBoundaries = func() {
			first = claim()
			mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1))
		}
		if second := claim(); !execution.IsEmergencyStop(second) {
			t.Errorf("second claim = %v", second)
		}
		return first
	})
	owner, worker, reference := claimed.owner, claimed.authority, claimed.reference
	state, _ := operationOutcome(t, owner, reference.OperationID)
	if _, live := owner.deliveries.Load(reference.OperationID); state != stateRunning || !live {
		t.Fatalf("the started invocation = %s with delivery %v", state, live)
	}
	request, err := worker.Request(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	response, err := makeProviderResponse(request, 3, map[string]any{"kind": "acknowledgement", "disposition": "refused", "reason": "unavailable"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.Publish(t.Context(), reference, response); err != nil {
		t.Errorf("the first worker could not settle its invocation: %v", err)
	}
	if state, _ = operationOutcome(t, owner, reference.OperationID); state != stateIndeterminate {
		t.Errorf("the settled invocation = %s", state)
	}
}

// trackedTrial counts the phases that follow the execution of a trial.
type trackedTrial struct {
	*temporalExperimentServices

	onObserve          func()
	captures, cleanups int
}

func (s *trackedTrial) Observe(ctx context.Context, request TrialUnitRequest, snapshot binding.RuntimeSnapshotV1) (TrialExecutionObservation, error) {
	if s.onObserve != nil {
		s.onObserve()
	}
	return s.temporalExperimentServices.Observe(ctx, request, snapshot)
}

func (s *trackedTrial) Capture(ctx context.Context, request TrialUnitRequest, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, TrialCaptureObservation, error) {
	s.captures++
	return s.temporalExperimentServices.Capture(ctx, request, snapshot)
}

func (s *trackedTrial) Cleanup(ctx context.Context, request TrialUnitRequest, outcome string, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, TrialCleanupObservation, error) {
	s.cleanups++
	return s.temporalExperimentServices.Cleanup(ctx, request, outcome, snapshot)
}

// activeTrial is an admitted experiment under a supervised owner.
type activeTrial struct {
	owner   *runtimeOwner
	actor   Identity
	service *trackedTrial
	id      string
}

func admitActiveTrial(t *testing.T) activeTrial {
	t.Helper()
	inputs := experimentRealizationFixture(t)
	owner, _ := experimentRuntimeOwner(t, inputs)
	configureTemporalExperimentBackend(t, owner, inputs.RealizationEnvelope.JSON())
	superviseFixture(t, owner, &testSupervisor{boundaries: []string{"native"}})
	actor := experimentTestActor{stopOperator, owner.targetRef()}
	service := &trackedTrial{temporalExperimentServices: readTemporalExperimentServices(t)}
	id, err := owner.AdmitExperiment(t.Context(), actor, ExperimentRequest{Inputs: inputs, Services: service, StoreFactory: assignedSQLiteRunStores(t, inputs)})
	if err != nil {
		t.Fatal(err)
	}
	return activeTrial{owner, actor, service, id}
}

// advance continues the experiment until it completes. It gives the last error.
func (a activeTrial) advance(t *testing.T) error {
	t.Helper()
	var last error
	for range 30 {
		progress, err := a.owner.AdvanceExperiment(t.Context(), a.actor, a.id)
		if last = err; err == nil && progress.State == "completed" {
			break
		}
	}
	return last
}

// snapshots gives the retained effects of each mounted trial.
func (a activeTrial) snapshots(t *testing.T) []provider.SnapshotState {
	t.Helper()
	var states []provider.SnapshotState
	for _, child := range a.owner.directory.mounts {
		state, err := child.loadSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, state)
	}
	return states
}

// This test shows that the fixture of TestStopActiveTrial gets to the later phases without a stop.
func TestStopAbsentTrial(t *testing.T) {
	trial := admitActiveTrial(t)
	if err := trial.advance(t); err != nil || trial.service.captures == 0 || trial.service.cleanups == 0 {
		t.Fatalf("ordinary trial = %d captures and %d cleanups, %v", trial.service.captures, trial.service.cleanups, err)
	}
}

func TestStopActiveTrial(t *testing.T) {
	trial := admitActiveTrial(t)
	var before []provider.SnapshotState
	trial.service.onObserve = func() {
		if before != nil {
			return
		}
		before = trial.snapshots(t)
		if _, err := EmergencyStop(t.Context(), trial.owner, trial.actor, stopRequest(trial.id, "stop-1", 1)); err != nil {
			t.Error(err)
		}
	}
	if err := trial.advance(t); !execution.IsEmergencyStop(err) || trial.service.captures != 0 || trial.service.cleanups != 0 {
		t.Errorf("stopped trial = %d captures and %d cleanups, %v", trial.service.captures, trial.service.cleanups, err)
	}
	if len(before) != 1 {
		t.Fatalf("active trials = %d", len(before))
	}
	entries, _ := before[0].Snapshot.Entries.Value()
	if after := trial.snapshots(t); len(entries) == 0 || !sameWire(after, before) {
		t.Errorf("the completed effect with %d entries was not kept", len(entries))
	}
}

// openRunFile opens a run ledger with its lease.
func openRunFile(t *testing.T, path, scope string) Options {
	t.Helper()
	ledger, err := store.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := ledger.Acquire(t.Context(), "target:stub")
	if err != nil {
		t.Fatal(err)
	}
	limits := stopSupervision()
	limits.Admission, limits.Commit = time.Minute, time.Minute
	return Options{RunScope: scope, Profile: profile.P1, Store: ledger, Lease: lease, Authority: startupAuthority{}, Clock: testStartupClock, Supervision: limits}
}

// openRunRoot opens a root owner. It releases the ledger if the owner does not open.
func openRunRoot(t *testing.T, path, scope string, supervisor execution.Supervisor) (*runtimeOwner, error) {
	t.Helper()
	options := openRunFile(t, path, scope)
	owner, err := newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, options, supervisor)
	if err != nil {
		_ = errors.Join(options.Store.Close(), options.Lease.Close())
	}
	return owner, err
}

func mountRunFile(t *testing.T, root *runtimeOwner, path, scope, parent string) (*runtimeOwner, error) {
	t.Helper()
	options := openRunFile(t, path, scope)
	child, err := root.mountScopedRun(t.Context(), options, parent)
	if err != nil {
		_ = errors.Join(options.Store.Close(), options.Lease.Close())
	}
	return child, err
}

func requireOwner(t *testing.T) func(*runtimeOwner, error) *runtimeOwner {
	t.Helper()
	return func(owner *runtimeOwner, err error) *runtimeOwner {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return owner
	}
}

func expectAncestryRefusal(t *testing.T, name string, owner *runtimeOwner, err error) {
	t.Helper()
	if err == nil {
		closeStopOwner(t, owner)
	}
	if err == nil || !strings.Contains(err.Error(), "runtime-run-ancestry-refused") {
		t.Errorf("%s = %v", name, err)
	}
}

func TestStopRunAncestry(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	rootPath, childPath := t.TempDir(), t.TempDir()
	must := requireOwner(t)
	root := must(openRunRoot(t, rootPath, "run:default", supervisor))
	child := must(mountRunFile(t, root, childPath, "run:child", ""))
	mustStop(t, root, stopRequest("run:child", "stop-1", 1))
	if _, _, err := submitStopEffect(t, child, "stopped", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Fatalf("work in the stopped run = %v", err)
	}
	closeStopOwner(t, root)

	owner, err := openRunRoot(t, childPath, "run:child", nil)
	expectAncestryRefusal(t, "mounted run as an independent root", owner, err)
	owner, err = openRunRoot(t, childPath, "run:child", &testSupervisor{boundaries: []string{"native"}})
	expectAncestryRefusal(t, "mounted run as a supervised root", owner, err)
	otherPath, otherSupervisor := t.TempDir(), &testSupervisor{boundaries: []string{"native"}}
	other := must(openRunRoot(t, otherPath, "run:default", otherSupervisor))
	owner, err = mountRunFile(t, other, childPath, "run:child", "")
	expectAncestryRefusal(t, "mounted run under a different root", owner, err)
	if state, _, workErr := submitStopEffect(t, other, "usable", unchangedEffect); workErr != nil || state != stateSucceeded {
		t.Errorf("work after the refused mount = %s, %v", state, workErr)
	}
	closeStopOwner(t, other)
	other = must(openRunRoot(t, otherPath, "run:default", otherSupervisor))
	must(mountRunFile(t, other, t.TempDir(), "run:child", ""))
	if state, _, workErr := submitStopEffect(t, other, "reopened", unchangedEffect); workErr != nil || state != stateSucceeded {
		t.Errorf("work after the root opened again = %s, %v", state, workErr)
	}
	closeStopOwner(t, other)

	reopened := must(openRunRoot(t, rootPath, "run:default", supervisor))
	recovered := must(mountRunFile(t, reopened, childPath, "run:child", ""))
	if _, _, err = submitStopEffect(t, recovered, "again", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Errorf("work after the correct recovery = %v", err)
	}
	closeStopOwner(t, reopened)
}

type ownedStore interface {
	provider.AtomicStore
	provider.OwnerBinding
}

// plainStore hides the stop journal of a ledger.
type plainStore struct{ ownedStore }

// A former root has stops in its own journal.
func TestStopFormerRoot(t *testing.T) {
	path := t.TempDir()
	must := requireOwner(t)
	former := must(openRunRoot(t, path, "run:former", &testSupervisor{boundaries: []string{"native"}}))
	mustStop(t, former, stopRequest("run:former", "stop-1", 1))
	closeStopOwner(t, former)
	root := must(openRunRoot(t, t.TempDir(), "run:default", &testSupervisor{boundaries: []string{"native"}}))
	defer closeStopOwner(t, root)
	owner, err := mountRunFile(t, root, path, "run:former", "")
	expectAncestryRefusal(t, "former root as a mounted run", owner, err)

	// This root has no stop store, so it cannot apply the stop of the former root.
	options := openRunFile(t, t.TempDir(), "run:default")
	options.Store = plainStore{options.Store.(ownedStore)}
	plain := must(newRuntimeOwner(t.Context(), &runtimeTarget{name: "stub"}, options))
	defer closeStopOwner(t, plain)
	owner, err = mountRunFile(t, plain, path, "run:former", "")
	expectAncestryRefusal(t, "former root under a root without stops", owner, err)
}

func TestStopRunParent(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	rootPath, childPath := t.TempDir(), t.TempDir()
	must := requireOwner(t)
	root := must(openRunRoot(t, rootPath, "run:default", supervisor))
	must(mountRunFile(t, root, childPath, "run:trial", "experiment-1"))
	closeStopOwner(t, root)
	for parent, admitted := range map[string]bool{"": false, "experiment-2": false, "experiment-1": true} {
		reopened := must(openRunRoot(t, rootPath, "run:default", supervisor))
		owner, err := mountRunFile(t, reopened, childPath, "run:trial", parent)
		if admitted {
			must(owner, err)
		} else {
			expectAncestryRefusal(t, "trial run with the parent "+parent, owner, err)
		}
		closeStopOwner(t, reopened)
	}
}
