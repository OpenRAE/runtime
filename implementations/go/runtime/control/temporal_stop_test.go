package control

import (
	"context"
	"testing"
	"time"

	sdkclient "go.temporal.io/sdk/client"

	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/temporal"
)

// TestTemporalStopRecovery stops a run between two workers and two owners.
// The workflow must end with the emergency cause and no more operations.
func TestTemporalStopRecovery(t *testing.T) {
	address := temporalFixtureAddress(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	connection, err := temporal.Dial(ctx, temporal.ClientOptions{Endpoint: address})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := connection.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	engine, err := sdkclient.DialContext(ctx, sdkclient.Options{HostPort: address, Namespace: "default"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)
	config := temporalFixtureConfiguration("stop")
	workflows, err := temporal.NewWorker(connection, config, temporal.WorkerOptions{Provider: &providerExecutionTestBackend{},
		EffectAuthority: unusedTemporalAuthority{}, ControlAuthority: unusedTemporalAuthority{}})
	if err != nil {
		t.Fatal(err)
	}
	runTemporalFixtureWorker(t, workflows)
	dispatcher, err := temporal.New(connection, config)
	if err != nil {
		t.Fatal(err)
	}
	fixture := temporalSequenceFixture{connection: connection, engine: engine, dispatcher: dispatcher, config: config}
	fixture.assertStoppedSequence(t)
}

func (fixture temporalSequenceFixture) assertStoppedSequence(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	open := temporalFixtureStore(t)
	ledger := open()
	first, plan := plannerRuntimeWithLedger(t, "name: example\nnodes:\n  server: {type: compute}\n", nil, ledger, acquireTemporalFixtureLease(t, ledger, "target:stub"))
	worker := sequenceWorker("stopped-state-worker")
	options := SequenceOptions{Kind: runProgramKind, ScopeID: first.scope, ExecutionID: "temporal-stopped-run",
		WorkerID: worker.ActorRef(), StateQueue: fixture.config.WorkflowQueue + ".stopped", Plan: plan}
	reference, authority := fixture.bindStopSequence(t, first, worker, options)
	probe := &replacementProbe{WorkerAuthority: authority, first: make(chan struct{})}
	stopWorker := startTemporalStateWorker(t, fixture.connection, fixture.config, reference, probe)
	id, err := fixture.dispatcher.SubmitRuntime(ctx, reference)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-probe.first:
	case <-ctx.Done():
		t.Fatal("the first worker did not commit progress")
	}
	stopWorker()
	request := stopRequest(first.scope, "stop-1", 1)
	mustStop(t, first, request)
	closeStopOwner(t, first)

	supervisor := &testSupervisor{boundaries: []string{"native"}, verify: func(execution.Binding) error { return nil }}
	reopened := open()
	second, err := newSupervisedOwner(t.Context(), first.target, Options{Profile: profile.P1, Store: reopened,
		Lease: acquireTemporalFixtureLease(t, reopened, "target:stub"), Authority: startupAuthority{}, Clock: testStartupClock}, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStopOwner(t, second)
	again, authority := fixture.bindStopSequence(t, second, worker, options)
	if again != reference {
		t.Fatal("the new owner changed the sequence reference")
	}
	defer startTemporalStateWorker(t, fixture.connection, fixture.config, reference, authority)()
	var state string
	if err = fixture.engine.GetWorkflow(ctx, id, "").Get(ctx, &state); err != nil || state != string(execution.EmergencyStop) {
		t.Fatalf("stopped sequence ended with %q, %v", state, err)
	}
	assertSequenceOperationCount(t, reopened, 1)
	mustStop(t, second, request)
	expectStopStatus(t, second, request, StopStopped)
}

//nolint:ireturn // The worker uses the public authority interface.
func (fixture temporalSequenceFixture) bindStopSequence(t *testing.T, owner *runtimeOwner, worker Identity,
	options SequenceOptions) (execution.RuntimeSequenceReference, execution.WorkerAuthority) {
	t.Helper()
	owner.distributed = fixture.dispatcher
	reference, err := owner.BindSequence(t.Context(), stopOperator, options)
	if err != nil {
		t.Fatal(err)
	}
	// This fixture runs provider operations locally.
	owner.distributed = nil
	authority, err := owner.WorkerAuthority(t.Context(), worker)
	if err != nil {
		t.Fatal(err)
	}
	return reference, authority
}
