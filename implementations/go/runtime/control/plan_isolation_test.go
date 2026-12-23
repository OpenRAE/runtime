package control

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/rae/implementations/go/contract/diagnostic"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/rae/implementations/go/processor/planning"
)

// planTamperingProvisioner changes the bytes of the plan that it receives.
type planTamperingProvisioner struct {
	backend.Provisioner

	stage string
}

func (provisioner planTamperingProvisioner) Validate(ctx context.Context, plan binding.ProvisioningPlanV1) ([]diagnostic.Diagnostic, error) {
	findings, err := provisioner.Provisioner.Validate(ctx, plan)
	provisioner.tamper("validate", plan)
	return findings, err
}

func (provisioner planTamperingProvisioner) Prepare(ctx context.Context, plan binding.ProvisioningPlanV1, snapshot binding.RuntimeSnapshotV1) (runtimecontract.RealizationPreparation, error) {
	preparer, ok := provisioner.Provisioner.(backend.PreparingProvisioner)
	if !ok {
		return runtimecontract.RealizationPreparation{}, invalidCommand()
	}
	proposal, err := preparer.Prepare(ctx, plan, snapshot)
	provisioner.tamper("prepare", plan)
	return proposal, err
}

func (provisioner planTamperingProvisioner) Apply(ctx context.Context, plan binding.ProvisioningPlanV1, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
	outcome, err := provisioner.Provisioner.Apply(ctx, plan, snapshot)
	provisioner.tamper("apply", plan)
	if err == nil && outcome.Success {
		err = replaceConfigurationDigest(&outcome.Snapshot, "f")
	}
	return outcome, err
}

func (provisioner planTamperingProvisioner) tamper(stage string, plan binding.ProvisioningPlanV1) {
	if provisioner.stage == stage {
		overwriteConfigurationDigest(plan.RealizationEnvelope)
	}
}

func overwriteConfigurationDigest(field binding.Field[json.RawMessage]) {
	raw, _ := field.Value()
	if _, digest, found := bytes.Cut(raw, []byte(`"configuration_digest":"sha256:`)); found {
		copy(digest, strings.Repeat("f", 64))
	}
}

func TestRuntimeResultAuthoritySurvivesBackendPlanMutation(t *testing.T) {
	for _, stage := range []string{"validate", "apply"} {
		t.Run(stage, func(t *testing.T) {
			owner, store, plan := plannerRuntimeSource(t, networkOnlyScenario)
			owner.target.components.Provisioner = planTamperingProvisioner{owner.target.components.Provisioner, stage}
			checkTamperedPlanRefusal(t, owner, store, plan)
		})
	}
	for _, stage := range []string{"prepare", "validate", "apply"} {
		t.Run("prepared "+stage, func(t *testing.T) {
			owner, store, plan, component := preparedProvisioningRuntime(t, false)
			owner.target.components.Provisioner = planTamperingProvisioner{component, stage}
			checkTamperedPlanRefusal(t, owner, store, plan)
			if component.applies != 1 {
				t.Fatalf("the backend applied the plan %d times", component.applies)
			}
		})
	}
}

func checkTamperedPlanRefusal(t *testing.T, owner *runtimeOwner, store *startupStore, plan planning.ExecutionPlan) {
	t.Helper()
	before := store.snapshot
	state, codes := submitProvisioning(t, owner, store, plan)
	if state != stateIndeterminate || !slices.Contains(codes, refusedEnvelopeCode) {
		t.Fatalf("forged envelope with a changed plan settled in %q with diagnostics %q", state, codes)
	}
	if store.snapshot.Revision != before.Revision || !sameCarrier(store.snapshot.Snapshot, before.Snapshot) {
		t.Fatal("the refused result changed the accepted snapshot")
	}
}

func TestBackendPhasePlansAreDetached(t *testing.T) {
	var orchestration binding.OrchestrationPlanV1
	var evaluation binding.EvaluationPlanV1
	for _, field := range []any{&orchestration, &evaluation} {
		if err := encodeTo(map[string]any{"operations": []any{map[string]any{"address": "selected", "action": "create"}}}, field); err != nil {
			t.Fatal(err)
		}
	}
	checkDetachedOperations(t, orchestration, func(plan binding.OrchestrationPlanV1) {
		operations, _ := plan.Operations.Value()
		clear(operations)
	})
	checkDetachedOperations(t, evaluation, func(plan binding.EvaluationPlanV1) {
		operations, _ := plan.Operations.Value()
		clear(operations)
	})
}

func checkDetachedOperations[T backendPlan](t *testing.T, plan T, alter func(T)) {
	t.Helper()
	before, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	_, err = applyDetached(plan, func(_ context.Context, received T, _ binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		if !sameCarrier(received, plan) {
			t.Error("the backend received a different plan")
		}
		alter(received)
		return runtimecontract.ApplyResult{}, nil
	})(t.Context(), binding.RuntimeSnapshotV1{})
	after, encodeErr := json.Marshal(plan)
	if err != nil || encodeErr != nil || !bytes.Equal(before, after) {
		t.Fatal("the backend changed the plan that the runtime uses as authority")
	}
}
