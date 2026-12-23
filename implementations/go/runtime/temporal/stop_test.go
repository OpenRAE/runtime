package temporal

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	sdkclient "go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
)

// stopAuthorityFixture is a worker authority that knows the committed stop.
type stopAuthorityFixture struct {
	*activityAuthorityFixture

	stopped  bool
	stopErr  error
	claimErr error
	effect   execution.EffectGrant
}

func (f *stopAuthorityFixture) Stopped(context.Context, execution.EngineReference) (bool, error) {
	return f.stopped, f.stopErr
}

func (f *stopAuthorityFixture) Claim(ctx context.Context, reference execution.EngineReference, caps binding.BackendOperationCapabilitiesV1,
	response binding.BackendOperationResponseV1) (execution.InvocationGrant, error) {
	if f.claimErr != nil {
		return execution.InvocationGrant{}, f.claimErr
	}
	grant, err := f.activityAuthorityFixture.Claim(ctx, reference, caps, response)
	grant.Effect = f.effect
	return grant, err
}

type stopProviderFixture struct {
	*activityProviderFixture

	fail   bool
	starts int
	grants []execution.EffectGrant
}

func (p *stopProviderFixture) StartOperation(ctx context.Context, request binding.BackendOperationRequestV1) (binding.BackendOperationResponseV1, error) {
	p.starts++
	p.grants = append(p.grants, execution.EffectGrants(ctx)...)
	if p.fail {
		return binding.BackendOperationResponseV1{}, errors.New("synthetic start outage")
	}
	return p.activityProviderFixture.StartOperation(ctx, request)
}

func invokeStopActivity(t *testing.T, vector wireVector, authority execution.WorkerAuthority, provider *stopProviderFixture) (string, error) {
	t.Helper()
	configuration := DefaultConfiguration()
	configuration.WorkerIdentity = "worker-1"
	activities, err := newOperationActivities(configuration, WorkerOptions{Provider: provider, EffectAuthority: authority, ControlAuthority: authority}, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := errors.Join(activities.calls.Close(), activities.jobs.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	return activities.invoke(t.Context(), vector.Payload, vector.ID)
}

func TestStopActivity(t *testing.T) {
	vectors := readPythonVectors(t)
	grant := execution.EffectGrant{GrantID: "grant:one", RequestDigest: "sha256:one", Attempt: 1}
	for name, c := range map[string]struct {
		authority stopAuthorityFixture
		fail      bool
		want      string
		starts    int
	}{
		"stop before the claim":       {stopAuthorityFixture{claimErr: execution.ErrEmergencyStop}, false, emergencyStopState, 0},
		"stop during the effect":      {stopAuthorityFixture{stopped: true, effect: grant}, true, emergencyStopState, 1},
		"failure without a stop":      {stopAuthorityFixture{}, true, indeterminateState, 1},
		"refused claim without stops": {stopAuthorityFixture{claimErr: execution.ErrStopUnsupported}, false, indeterminateState, 0},
	} {
		t.Run(name, func(t *testing.T) {
			authority := c.authority
			authority.activityAuthorityFixture = &activityAuthorityFixture{request: vectors.Request}
			provider := &stopProviderFixture{activityProviderFixture: &activityProviderFixture{vectors: vectors}, fail: c.fail}
			state, err := invokeStopActivity(t, vectors.Starts[0], &authority, provider)
			if err != nil || state != c.want || provider.starts != c.starts {
				t.Errorf("activity = %q, %v after %d starts", state, err, provider.starts)
			}
			if c.authority.effect.GrantID != "" && (len(provider.grants) != 1 || provider.grants[0].GrantID != grant.GrantID) {
				t.Errorf("backend grants = %+v", provider.grants)
			}
		})
	}
}

// recoveredStopFixture fails the first lookups of a stop that the ledger already has.
type recoveredStopFixture struct {
	*stopAuthorityFixture

	outages, lookups int
}

func (f *recoveredStopFixture) Stopped(context.Context, execution.EngineReference) (bool, error) {
	f.lookups++
	if f.lookups <= f.outages {
		return false, errors.New("synthetic ledger outage")
	}
	return true, nil
}

func TestStopLookupRecovery(t *testing.T) {
	vectors := readPythonVectors(t)
	for name, c := range map[string]struct {
		outages int
		want    string
	}{"recovered lookup": {1, emergencyStopState}, "continuous outage": {10, ""}} {
		t.Run(name, func(t *testing.T) {
			authority := &recoveredStopFixture{outages: c.outages, stopAuthorityFixture: &stopAuthorityFixture{
				activityAuthorityFixture: &activityAuthorityFixture{request: vectors.Request}}}
			provider := &stopProviderFixture{activityProviderFixture: &activityProviderFixture{vectors: vectors}, fail: true}
			configuration := DefaultConfiguration()
			configuration.WorkerIdentity = "worker-1"
			activities, err := newOperationActivities(configuration, WorkerOptions{Provider: provider, EffectAuthority: authority, ControlAuthority: authority}, 1, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if closeErr := errors.Join(activities.calls.Close(), activities.jobs.Close()); closeErr != nil {
					t.Error(closeErr)
				}
			}()
			environment := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
			environment.SetTestTimeout(20 * time.Second)
			environment.SetStartWorkflowOptions(sdkclient.StartWorkflowOptions{ID: vectors.Starts[0].ID})
			for activityName, run := range map[string]func(context.Context, json.RawMessage, string) (string, error){
				invokeName: activities.invoke, indeterminateName: activities.indeterminate} {
				environment.RegisterActivityWithOptions(func(ctx context.Context, payload json.RawMessage) (string, error) {
					return run(ctx, payload, vectors.Starts[0].ID)
				}, activity.RegisterOptions{Name: activityName})
			}
			environment.ExecuteWorkflow(operationWorkflow, vectors.Starts[0].Payload)
			var state string
			err = environment.GetWorkflowResult(&state)
			if state != c.want || (err == nil) != (c.want != "") || provider.starts != 1 {
				t.Errorf("workflow = %q, %v after %d starts", state, err, provider.starts)
			}
		})
	}
}

func TestStopReplay(t *testing.T) {
	vectors := readPythonVectors(t)
	for name, c := range map[string]struct {
		run      any
		activity string
		vector   wireVector
	}{
		"operation":   {operationWorkflow, invokeName, vectors.Starts[0]},
		"supervision": {supervisionWorkflow, controlName, vectors.Starts[1]},
		"run":         {runWorkflow, advanceName, vectors.Starts[2]},
		"experiment":  {experimentWorkflow, advanceName, vectors.Starts[3]},
	} {
		t.Run(name, func(t *testing.T) {
			environment := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
			environment.SetTestTimeout(20 * time.Second)
			environment.SetStartWorkflowOptions(sdkclient.StartWorkflowOptions{ID: c.vector.ID})
			calls := 0
			environment.RegisterActivityWithOptions(func(context.Context, json.RawMessage) (string, error) {
				calls++
				return emergencyStopState, nil
			}, activity.RegisterOptions{Name: c.activity})
			environment.ExecuteWorkflow(c.run, c.vector.Payload)
			var state string
			if err := environment.GetWorkflowResult(&state); err != nil || state != emergencyStopState || calls != 1 {
				t.Errorf("workflow = %q, %v after %d activities", state, err, calls)
			}
		})
	}
	if pendingOperation(emergencyStopState) || !validOperationState(emergencyStopState) || !validSequenceState(emergencyStopState) {
		t.Error("an emergency stop is not a terminal state")
	}
}
