package control

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const emergencyStopCode = "runtime.control-plane.emergency-stop"

// racingJournal hides the stop from the early check until a grant finds it.
// It is the order in which a stop commits after the check and before the grant.
type racingJournal struct {
	provider.StopStore

	mu    sync.Mutex
	found bool
}

func (j *racingJournal) GrantEffect(ctx context.Context, admission provider.EffectAdmission) (execution.EffectGrant, error) {
	grant, err := j.StopStore.GrantEffect(ctx, admission)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.found = j.found || execution.IsEmergencyStop(err)
	return grant, err
}

func (j *racingJournal) ExecutionStopped(ctx context.Context, path []string) (bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.found {
		return false, nil
	}
	return j.StopStore.ExecutionStopped(ctx, path)
}

func commitRacingStop(t *testing.T, owner *runtimeOwner) {
	t.Helper()
	stops := owner.directory.stops
	stops.store = &racingJournal{StopStore: stops.store}
	mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1))
}

func retainedCodes(t *testing.T, owner *runtimeOwner) []string {
	t.Helper()
	records, err := owner.store.LoadRecords(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, record := range records {
		codes = append(codes, firstDiagnosticCode(t, record.Status()))
	}
	return codes
}

// stopEffectCase gives the owner of one effect site. Its run function gives the number of started effects.
type stopEffectCase struct {
	name string
	open func(*testing.T) (*runtimeOwner, func(*testing.T) int)
}

func providerStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	owner, store := emptyOwner(t)
	owner.evidence, owner.generation = providerExecutionEvidence{}, 1
	native := installProviderResultBackend(t, owner, store, true)
	return owner, func(t *testing.T) int {
		t.Helper()
		if _, err := owner.submitProviderEffect(t.Context(), stopOperator, workerEffectFixture()); err != nil {
			t.Fatal(err)
		}
		return native.starts
	}
}

func workerStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	owner, store := emptyOwner(t)
	dispatcher := &workerDispatcher{}
	owner.distributed, owner.workerID = dispatcher, dispatcher.WorkerIdentity()
	owner.evidence, owner.generation = providerExecutionEvidence{}, 1
	native := installProviderResultBackend(t, owner, store, true)
	return owner, func(t *testing.T) int {
		t.Helper()
		if _, err := owner.submitProviderEffect(t.Context(), stopOperator, workerEffectFixture()); err != nil {
			t.Fatal(err)
		}
		worker, err := owner.WorkerAuthority(t.Context(), sequenceWorker(dispatcher.WorkerIdentity()))
		if err != nil {
			t.Fatal(err)
		}
		return claimStopWorker(t, worker, dispatcher.admitted.Reference, native)
	}
}

// claimStopWorker claims one invocation and settles it if the claim gives a grant.
func claimStopWorker(t *testing.T, worker execution.WorkerAuthority, reference execution.EngineReference, native *providerExecutionTestBackend) int {
	t.Helper()
	request, err := worker.Request(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	willing, err := native.CheckOperation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := worker.Claim(t.Context(), reference, native.caps, willing)
	if execution.IsEmergencyStop(err) {
		if stopped, stopErr := requireType[execution.StopWorker](t, worker).Stopped(t.Context(), reference); stopErr != nil || !stopped {
			t.Errorf("worker stop = %v, %v", stopped, stopErr)
		}
		return 0
	}
	if err != nil || grant.Effect.GrantID == "" {
		t.Fatalf("worker grant = %+v, %v", grant.Effect, err)
	}
	response, err := makeProviderResponse(request, 3, map[string]any{"kind": "acknowledgement", "disposition": "refused", "reason": "unavailable"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.Publish(t.Context(), reference, response); err != nil {
		t.Fatal(err)
	}
	return 1
}

func workflowStopCase(remote bool) func(*testing.T) (*runtimeOwner, func(*testing.T) int) {
	return func(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
		t.Helper()
		owner, store, plan := plannerRuntimeSource(t, workflowTestSource)
		component := &workflowTestOrchestrator{Orchestrator: owner.target.components.Orchestrator, store: store}
		var native *providerExecutionTestBackend
		if remote {
			owner.evidence, owner.generation = providerExecutionEvidence{}, 1
			native = installProviderResultBackend(t, owner, store, false)
			native.terminalAbsent = stateFailed
			if err := setField(&native.caps.SupportedOperationKinds, []string{"orchestration"}); err != nil {
				t.Fatal(err)
			}
		}
		return owner, func(t *testing.T) int {
			t.Helper()
			submitWorkflowFixture(t, owner, component, plan)
			if remote {
				return native.starts
			}
			return len(component.steps)
		}
	}
}

func schedulingStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	owner, store := emptyOwner(t)
	installScheduling(t, owner, schedulingModel(t))
	fixture := schedulingReferenceFixtureAt(t, owner, "scheduling-due.json")
	owner.target.components.Participant = fixture
	store.snapshot.Snapshot = fixture.reference.Before
	return owner, func(t *testing.T) int {
		t.Helper()
		_, err := owner.ApplyScheduling(t.Context(), stopOperator, SchedulingRequest{Action: "run-due", IdempotencyKey: "stop"})
		if err != nil && !execution.IsEmergencyStop(err) {
			t.Fatal(err)
		}
		if fixture.calls == 0 && !sameWire(store.snapshot.Snapshot.ParticipantBehaviorHistory, fixture.reference.Before.ParticipantBehaviorHistory) {
			t.Error("a refused action changed the participant history")
		}
		return fixture.calls
	}
}

func concurrentStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	rig := newToolRig(t, "scheduling-concurrent-tools.sdl.yaml", toolClaim(4, 2))
	return rig.owner, func(t *testing.T) int {
		t.Helper()
		if _, err := rig.apply(t, "stop"); err != nil && !execution.IsEmergencyStop(err) {
			t.Fatal(err)
		}
		return len(rig.native.batches)
	}
}

func mixedStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	h := newMixedEdgeCase(t)
	return h.owner, func(t *testing.T) int {
		t.Helper()
		h.submit(t)
		return h.services.starts
	}
}

func governedStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	owner := governedProductionTestOwner(t)
	identity, request, _, native := prepareGovernedTestAction(t, owner, "", nil)
	return owner, func(t *testing.T) int {
		t.Helper()
		if _, err := owner.Submit(t.Context(), identity, request); err != nil {
			t.Fatal(err)
		}
		return native.calls
	}
}

func deliveryStopCase(t *testing.T) (*runtimeOwner, func(*testing.T) int) {
	t.Helper()
	rig := newDeliveryToolRig(t, nil)
	return rig.owner, func(t *testing.T) int {
		t.Helper()
		if _, err := rig.owner.InvokeParticipantDelivery(t.Context(), rig.actor, rig.request); err != nil {
			t.Fatal(err)
		}
		return rig.runtime.calls
	}
}

func TestStopEffectStarts(t *testing.T) {
	for _, c := range []stopEffectCase{
		{"provider", providerStopCase}, {"worker", workerStopCase},
		{"workflow step", workflowStopCase(false)}, {"workflow provider step", workflowStopCase(true)},
		{"scheduled action", schedulingStopCase}, {"concurrent batch", concurrentStopCase},
		{"mixed runtime", mixedStopCase}, {"governed action", governedStopCase}, {"delivery invocation", deliveryStopCase},
	} {
		t.Run(c.name+" granted", func(t *testing.T) {
			owner, run := c.open(t)
			supervisor := &testSupervisor{boundaries: []string{"native"}}
			superviseFixture(t, owner, supervisor)
			starts := run(t)
			if grants, _, _ := supervisor.counts(); starts == 0 || grants < starts {
				t.Errorf("%d effects started with %d grants", starts, grants)
			}
		})
		t.Run(c.name+" stopped", func(t *testing.T) {
			owner, run := c.open(t)
			supervisor := &testSupervisor{boundaries: []string{"native"}}
			superviseFixture(t, owner, supervisor)
			commitRacingStop(t, owner)
			if starts := run(t); starts != 0 {
				t.Errorf("%d effects started after the stop", starts)
			}
			if grants, _, _ := supervisor.counts(); grants != 0 {
				t.Errorf("the supervisor received %d grants after the stop", grants)
			}
			if codes := retainedCodes(t, owner); !slices.Contains(codes, emergencyStopCode) {
				t.Errorf("retained causes = %v", codes)
			}
		})
	}
}

func TestStopTools(t *testing.T) {
	t.Run("autonomous", func(t *testing.T) {
		rig := newToolRig(t, "scheduling-tools.sdl.yaml", toolClaim(4, 2))
		superviseFixture(t, rig.owner, &testSupervisor{boundaries: []string{"native"}})
		var refusal string
		rig.native.script = func(tb testing.TB, port backend.InvocationToolActionPort) {
			tb.Helper()
			action := admitTool(tb, port, "call-1")
			commitRacingStop(t, rig.owner)
			receipt, err := port.Dispatch(t.Context(), action)
			if err != nil || receipt.Accepted {
				tb.Errorf("tool dispatch after the stop = %+v, %v", receipt, err)
			}
			refusal = refusalOf(receipt.Refusal)
		}
		if _, err := rig.apply(t, "stop"); err != nil {
			t.Fatal(err)
		}
		if refusal != refuseAdmissionClosed || len(rig.toolRecords()[stateSucceeded]) != 0 {
			t.Errorf("tool refusal = %q", refusal)
		}
	})
	t.Run("delivery", func(t *testing.T) {
		var rig *deliveryToolRig
		var dispatchErr error
		stop := func() { commitRacingStop(t, rig.owner) }
		rig = newDeliveryToolRig(t, func(ctx context.Context, port backend.DeliveryToolActionPort) (binding.ParticipantDeliveryInvocationOutcomeV1, error) {
			stop()
			_, dispatchErr = admitDispatchAndComplete(ctx, t, rig, port)
			return deliveryOutcome("failed"), nil
		})
		superviseFixture(t, rig.owner, &testSupervisor{boundaries: []string{"native"}})
		if _, err := rig.owner.InvokeParticipantDelivery(t.Context(), rig.actor, rig.request); err != nil {
			t.Fatal(err)
		}
		if dispatchErr == nil || !strings.Contains(dispatchErr.Error(), refuseAdmissionClosed) {
			t.Errorf("tool dispatch after the stop = %v", dispatchErr)
		}
	})
}

func TestStopNoCleanup(t *testing.T) {
	prefix, _, _ := strings.Cut(workflowTestSource, "    steps:")
	owner, store, plan := plannerRuntimeSource(t, prefix+`    compensation: {mode: automatic, on: [failed]}
    steps:
      execute: {type: objective, objective: first, on_success: refuse, compensate_with: cleanup}
      refuse: {type: objective, objective: first, on_success: finish}
      finish: {type: end}
  cleanup:
    start: undo
    steps:
      undo: {type: objective, objective: first, on_success: undone}
      undone: {type: end}
`)
	superviseFixture(t, owner, &testSupervisor{boundaries: []string{"native"}})
	component := &stoppingOrchestrator{step: "refuse", stop: func() { mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1)) }}
	component.Orchestrator, component.store, component.failStep = owner.target.components.Orchestrator, store, "refuse"
	owner.target.components.Orchestrator = component
	command := workflowFixtureCommand(t, owner, plan)
	receipt, err := owner.Submit(t.Context(), stopOperator, Request{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"execute", "refuse"}; !slices.Equal(component.steps, want) {
		t.Errorf("steps = %v, want %v", component.steps, want)
	}
	id, _ := receipt.OperationId.Value()
	if state, code := operationOutcome(t, owner, id); state != stateIndeterminate || code != emergencyStopCode {
		t.Errorf("stopped workflow = %s, %s", state, code)
	}
}

// stoppingOrchestrator stops the execution while one step is active.
type stoppingOrchestrator struct {
	workflowTestOrchestrator

	step string
	stop func()
}

func (o *stoppingOrchestrator) DispatchStep(ctx context.Context, request binding.WorkflowStepDispatchV1) (binding.WorkflowStepResponseV1, error) {
	if name, _ := request.StepName.Value(); name == o.step {
		o.stop()
	}
	return o.workflowTestOrchestrator.DispatchStep(ctx, request)
}

func TestStopReconcile(t *testing.T) {
	owner, store := emptyOwner(t)
	bindTestInvocation(t, store)
	superviseFixture(t, owner, &testSupervisor{boundaries: []string{"native"}})
	calls := 0
	owner.target.components.Operations = supervisedBackend{reconcile: func(control binding.BackendOperationControlV1) (binding.BackendOperationResponseV1, error) {
		calls++
		return supervisedReconciliationResponse(store, control)
	}}
	mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1))
	_, err := owner.SuperviseOperation(t.Context(), startupIdentity("supervisor"), SupervisionRequest{OperationID: interruptedID, ControlID: "after-stop", Action: Reconcile})
	if !execution.IsEmergencyStop(err) || calls != 0 {
		t.Errorf("reconciliation after the stop = %v with %d calls", err, calls)
	}
}

func TestStopSequence(t *testing.T) {
	owner, _, plan := plannerRuntime(t)
	superviseFixture(t, owner, &testSupervisor{boundaries: []string{"native"}})
	reference, err := owner.BindSequence(t.Context(), stopOperator, SequenceOptions{Kind: "run", ScopeID: owner.scope, ExecutionID: "once",
		WorkerID: "worker:one", StateQueue: "state", Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	worker := sequenceWorker("worker:one")
	if state, advanceErr := owner.AdvanceSequence(t.Context(), worker, reference); advanceErr != nil || state != stateProgress {
		t.Fatalf("sequence before the stop = %q, %v", state, advanceErr)
	}
	mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1))
	if state, advanceErr := owner.AdvanceSequence(t.Context(), worker, reference); !execution.IsEmergencyStop(advanceErr) {
		t.Errorf("sequence after the stop = %q, %v", state, advanceErr)
	}
}

func TestStopExperiment(t *testing.T) {
	inputs := experimentRealizationFixture(t)
	owner, _ := experimentRuntimeOwner(t, inputs)
	superviseFixture(t, owner, &testSupervisor{boundaries: []string{"native"}})
	actor := experimentTestActor{stopOperator, owner.targetRef()}
	id, err := owner.AdmitExperiment(t.Context(), actor, ExperimentRequest{Inputs: inputs, Services: readTemporalExperimentServices(t),
		StoreFactory: assignedSQLiteRunStores(t, inputs), OutcomeVerifier: &originalAssignedReader{t: t, identity: actor}})
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := experimentSchedule(inputs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.AssignTrial(t.Context(), actor, id, schedule[0], "worker-a", 1); err == nil || !strings.Contains(err.Error(), execution.ErrStopUnsupported.Error()) {
		t.Errorf("remote assignment of a supervised owner = %v", err)
	}
	receipt, err := EmergencyStop(t.Context(), owner, actor, stopRequest(id, "stop-1", 1))
	if err != nil || receipt.RootID != owner.scope {
		t.Fatalf("experiment stop = %+v, %v", receipt, err)
	}
	if progress, advanceErr := owner.AdvanceExperiment(t.Context(), actor, id); !execution.IsEmergencyStop(advanceErr) {
		t.Errorf("experiment after the stop = %+v, %v", progress, advanceErr)
	}
}
