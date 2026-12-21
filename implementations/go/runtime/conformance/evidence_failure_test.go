package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	portable "github.com/OpenRAE/rae/implementations/go/conformance"
	"github.com/OpenRAE/rae/implementations/go/conformance/realization"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
)

func TestProbeInputFailuresCannotProduceEvidence(t *testing.T) {
	broken := json.RawMessage(`{`)
	for _, doc := range []map[string]any{{"invalid": broken}, {keySchemaVersion: "runtime-snapshot/v1", "entries": true}} {
		if _, err := defaultedSnapshot(doc); err == nil {
			t.Fatal("malformed snapshot supplied evidence")
		}
	}
	if document(broken) != nil || document([]any{}) != nil {
		t.Fatal("non-object supplied a probe document")
	}
	if _, err := participantExecutionInitialState(map[string]any{"execution_bindings": []any{map[string]any{"action_contract_address": broken}}}); err == nil {
		t.Fatal("malformed execution binding acquired a digest")
	}
	state, err := participantExecutionInitialState(nil)
	if err != nil || state["capacity"] != int64(2) {
		t.Fatal("default execution capacity was lost", err)
	}
	if targetName(Target{Providers: control.TargetOptions{Name: "installed-alias"}}) != "installed-alias" {
		t.Fatal("provider alias was lost")
	}
	if _, err = admittedBytes(broken); err == nil {
		t.Fatal("invalid raw bytes acquired admission")
	}
	if err = driveTargetPhase(t.Context(), nil, nil, nil, control.Provisioning); err == nil {
		t.Fatal("absent registered plan was dispatched")
	}
	if _, err = targetProvisioning(t.Context(), nil, nil, nil); err == nil {
		t.Fatal("absent plan supplied provisioning evidence")
	}
}

type failedExecutionReadPlane struct {
	*boundaryReadPlane

	state binding.ParticipantExecutionServiceStateV1
	err   error
}

func (p *failedExecutionReadPlane) ParticipantExecutionState(context.Context, control.Identity, string) (binding.ParticipantExecutionServiceStateV1, int64, error) {
	return p.state, 0, p.err
}

func TestExecutionProbeRequiresSuccessfulDispatchAndReadback(t *testing.T) {
	for _, variant := range []string{"unknown-action", "submit", "status", "readback", "missing-evidence", "success"} {
		t.Run(variant, func(t *testing.T) {
			checkExecutionProbeReadback(t, variant)
		})
	}
}

func TestMixedReportRefusesMissingComponentsAndMalformedEvidence(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	reference := mixedReferenceForRequest(t, MixedRequest{CaseID: "edge-executes"})
	configuration := MixedConfiguration{Installation: mixedLiveInstallation(t, reference)}
	configuration.Installation.Components["missing"] = nil
	if _, err = runner.mixedComponents(configuration); err == nil {
		t.Fatal("nil component supplied a coordinate")
	}
	if _, err = runner.mixedConfigurationDigest(configuration, binding.MixedBackendExecutionBindingV1{}); err == nil {
		t.Fatal("nil component supplied a configuration digest")
	}
	measurement := newMixedMeasurement()
	measurement.configuration = configuration
	if _, err = runner.mixedReportBinding(mixedCaseDef{}, measurement); err == nil {
		t.Fatal("nil component supplied a report binding")
	}
	if _, err = runner.mixedCompositionResult(mixedCaseDef{}, measurement, portable.Case{}); err == nil {
		t.Fatal("nil component supplied a passing composition result")
	}
	measurement.configuration.Installation.Components = map[string]control.Target{}
	measurement.read.reports = []map[string]any{{"stage": map[string]any{"invalid": json.RawMessage(`{`)}}}
	if _, err = runner.mixedReportBinding(mixedCaseDef{}, measurement); err == nil {
		t.Fatal("unreadable stage evidence supplied a report")
	}
}

func TestPositiveRealizationRequiresAPlanAndAcceptance(t *testing.T) {
	result := realizationMeasuredCase("missing-plan", realizationContext{}, realization.Request{}, realization.Evidence{CleanupVerified: true})
	if result.Passed {
		t.Fatal("missing plan acquired positive realization evidence")
	}
	if _, valid := recoveryOperationPolicies([]map[string]any{{"execution_policy": map[string]any{}}}, "terminate"); valid {
		t.Fatal("unbound recovery policy passed")
	}
	if slicesContainDiagnosticPrefix(nil, "execution-policy.") {
		t.Fatal("absent diagnostics established recovery disclosure")
	}
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	result, err = runner.authoredRecovery(t.Context(), Target{}, ModularSelection{}, nil)
	if err != nil || result.Passed {
		t.Fatal("invalid target acquired authored recovery proof", err)
	}
}

func checkExecutionProbeReadback(t *testing.T, variant string) {
	t.Helper()
	plane := &failedExecutionReadPlane{boundaryReadPlane: &boundaryReadPlane{}}
	if err := json.Unmarshal([]byte(`{"operation_id":"probe","accepted":true}`), &plane.receipt); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"state":"succeeded"}`), &plane.status); err != nil {
		t.Fatal(err)
	}
	action := "pause"
	switch variant {
	case "unknown-action":
		action = "unknown"
	case "submit":
		plane.submitErr = errors.New("synthetic submit failure")
	case "status":
		plane.failOperationAt = 1
	case "readback":
		plane.err = errors.New("synthetic readback failure")
	case "success":
		if err := json.Unmarshal([]byte(`{"evidence_refs":["probe:evidence"],"last_transition_ref":"operation:probe"}`), &plane.state); err != nil {
			t.Fatal(err)
		}
	}
	result, err := participantExecutionOperation(t.Context(), plane, operator("target:stub"), action, 0)
	if err != nil || result.Passed != (variant == "success") {
		t.Fatalf("dispatch/readback failure classification: %+v %v", result, err)
	}
}
