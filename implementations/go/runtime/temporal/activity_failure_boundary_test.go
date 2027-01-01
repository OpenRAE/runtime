package temporal

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
)

type unavailableActivityProvider struct {
	*activityProviderFixture

	fail string
}

func (p *unavailableActivityProvider) OperationCapabilities(ctx context.Context) (binding.BackendOperationCapabilitiesV1, error) {
	if p.fail == "capabilities" {
		return binding.BackendOperationCapabilitiesV1{}, errors.New("synthetic capability outage")
	}
	return p.activityProviderFixture.OperationCapabilities(ctx)
}
func (p *unavailableActivityProvider) CheckOperation(ctx context.Context, r binding.BackendOperationRequestV1) (binding.BackendOperationResponseV1, error) {
	if p.fail == "admission" {
		return binding.BackendOperationResponseV1{}, errors.New("synthetic admission outage")
	}
	return p.activityProviderFixture.CheckOperation(ctx, r)
}
func (p *unavailableActivityProvider) StartOperation(ctx context.Context, r binding.BackendOperationRequestV1) (binding.BackendOperationResponseV1, error) {
	if p.fail == "start" {
		return binding.BackendOperationResponseV1{}, errors.New("synthetic start outage")
	}
	return p.activityProviderFixture.StartOperation(ctx, r)
}

func TestActivityFailuresRefuseUnprovenDelivery(t *testing.T) {
	vectors := readPythonVectors(t)
	cfg := DefaultConfiguration()
	cfg.WorkerIdentity = "worker-1"
	for _, failure := range []string{"capabilities", "admission", "start"} {
		t.Run(failure, func(t *testing.T) {
			authority := &activityAuthorityFixture{request: vectors.Request}
			provider := &unavailableActivityProvider{activityProviderFixture: &activityProviderFixture{vectors: vectors}, fail: failure}
			activities, err := newOperationActivities(cfg, WorkerOptions{Provider: provider, EffectAuthority: authority, ControlAuthority: authority}, 1, 1)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if closeErr := errors.Join(activities.calls.Close(), activities.jobs.Close()); closeErr != nil {
					t.Error(closeErr)
				}
			})
			reference, err := decodeOperation(vectors.Starts[0].Payload)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = activities.startEffect(t.Context(), reference, vectors.Request); err == nil {
				t.Fatal("provider outage confirmed delivery")
			}
		})
	}
}

func TestActivityReferencesFailBeforeAuthorityDispatch(t *testing.T) {
	activities := new(operationActivities)
	for _, call := range []func(context.Context, json.RawMessage, string) (string, error){activities.observe, activities.supervise, activities.indeterminate} {
		if _, err := call(t.Context(), json.RawMessage(`{`), "workflow"); err == nil {
			t.Fatal("malformed reference reached authority")
		}
	}
	vectors := readPythonVectors(t)
	reference, err := decodeOperation(vectors.Starts[0].Payload)
	if err != nil {
		t.Fatal(err)
	}
	authority := &activityAuthorityFixture{failure: errors.New("synthetic authority outage")}
	if _, err = retainedRequest(t.Context(), authority, reference); err == nil {
		t.Fatal("failed authority supplied a retained request")
	}
	authority.failure = nil
	if _, err = retainedRequest(t.Context(), authority, reference); err == nil {
		t.Fatal("empty retained request matched its commitment")
	}
	if matchesRequest(vectors.Request, "different", reference) {
		t.Fatal("foreign commitment matched the retained request")
	}
}

func TestActivityStateAndBudgetRefusals(t *testing.T) {
	var err error
	activities := new(operationActivities)
	if _, err = operationStatus(binding.OperationStatusV1{}, nil); err == nil {
		t.Fatal("missing operation state was accepted")
	}
	if _, err = operationStatus(binding.OperationStatusV1{}, errors.New("synthetic read failure")); err == nil {
		t.Fatal("status read failure was discarded")
	}
	if _, err = operationActivityState("unknown", nil); err == nil {
		t.Fatal("unknown activity result was accepted")
	}
	if _, err = operationActivityState("", errors.New("synthetic activity failure")); err == nil {
		t.Fatal("activity failure was discarded")
	}
	if validOperationState("unknown") {
		t.Fatal("unknown operation state was terminal")
	}
	if pollInterval(1) != 250*time.Millisecond {
		t.Fatal("poll interval lost its lower bound")
	}
	if _, err = contractBytes(json.RawMessage(`{`)); err == nil {
		t.Fatal("invalid carrier acquired transport bytes")
	}
	if _, err = callGranted(t.Context(), nil, execution.Effect, func() time.Duration { return 0 }, func(context.Context) (string, error) { t.Fatal("empty budget dispatched work"); return "", nil }); err == nil {
		t.Fatal("empty delivery budget was accepted")
	}
	if _, _, err = activities.controlMethod(binding.BackendOperationControlV1{}); err == nil {
		t.Fatal("unknown control action acquired a provider method")
	}
	for _, action := range []string{"reconcile", "cancel"} {
		var command binding.BackendOperationControlV1
		if err = command.Action.UnmarshalJSON([]byte(`"` + action + `"`)); err != nil {
			t.Fatal(err)
		}
		activities.provider = &activityProviderFixture{}
		if method, kinds, methodErr := activities.controlMethod(command); methodErr != nil || method == nil || len(kinds) == 0 {
			t.Fatal("approved control action lost its delivery method", methodErr)
		}
	}
}

func TestWorkerConstructionAndSequenceRefuseMissingAuthority(t *testing.T) {
	var err error
	if _, err = NewWorker(nil, Configuration{}, WorkerOptions{}); err == nil {
		t.Fatal("invalid worker configuration was admitted")
	}
	if _, err = NewRuntimeWorker(nil, Configuration{}, RuntimeWorkerOptions{}); err == nil {
		t.Fatal("invalid runtime worker configuration was admitted")
	}
	if _, err = NewWorker(nil, DefaultConfiguration(), WorkerOptions{}); err == nil {
		t.Fatal("worker without a client or ports was admitted")
	}
	if installed(nil) {
		t.Fatal("missing port was installed")
	}
	if _, err = advanceRuntimeActivity(t.Context(), nil, RuntimeWorkerOptions{}, json.RawMessage(`{`), "workflow"); err == nil {
		t.Fatal("invalid sequence reference was dispatched")
	}
}
