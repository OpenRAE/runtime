package conformance

import (
	"context"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

type unavailablePolicyPlane struct {
	*boundaryReadPlane

	controlErr error
}

func (p *unavailablePolicyPlane) RecordParticipantControl(context.Context, control.Identity, string, admission.Fragment, *control.CrossingEvidence, string) (binding.OperationReceiptV1, error) {
	return p.receipt, p.controlErr
}

func TestPolicyMeasurementRequiresBothSnapshotsAndTheControlResult(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	target := policyTarget(t)
	for _, variant := range []string{"before", "after", "control", "audit", "initialize", "status", "healthy"} {
		t.Run(variant, func(t *testing.T) { checkPolicyMeasurementReadback(t, runner, target, variant) })
	}
}
func checkPolicyMeasurementReadback(t *testing.T, runner *Runner, target Target, variant string) {
	t.Helper()
	plane := &unavailablePolicyPlane{boundaryReadPlane: &boundaryReadPlane{}}
	if err := plane.receipt.OperationId.UnmarshalJSON([]byte(`"operation"`)); err != nil {
		t.Fatal(err)
	}
	if err := plane.receipt.Accepted.UnmarshalJSON([]byte(`true`)); err != nil {
		t.Fatal(err)
	}
	if err := plane.status.State.UnmarshalJSON([]byte(`"succeeded"`)); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("synthetic policy read failure")
	switch variant {
	case "before":
		plane.failSnapshotAt = 1
	case "after":
		plane.failSnapshotAt = 2
	case "control":
		plane.controlErr = failure
	case "audit":
		plane.auditErr = failure
	case "initialize":
		plane.submitErr = failure
	case "status":
		plane.failOperationAt = 2
	}
	ledger := store.NewMemory()
	if err := ledger.AdmitRuntime(t.Context(), "target:stub", "run:default"); err != nil {
		t.Fatal(err)
	}
	owner := &probeOwner{plane: plane, store: ledger, counts: newCounts()}
	probe := PolicyCase{Participant: "participants.agent", Episode: "episode", Identity: operator("target:stub"), Operation: "supervisory-control", Feature: "participant_ingress_admission"}
	measured, err := runner.measurePolicy(t.Context(), owner, target, probe)
	if (err == nil) != (variant == "healthy") {
		t.Fatal("unavailable policy evidence was treated as measured", variant, err)
	}
	if variant == "healthy" && measured.Effective != measured.Declared {
		t.Fatal("absence of a changed disposition lost the declared support level")
	}
}
