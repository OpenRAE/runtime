package control

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/rae/implementations/go/processor"
	"github.com/OpenRAE/rae/implementations/go/processor/planning"
	"github.com/OpenRAE/rae/implementations/go/sdl"
)

const (
	networkOnlyScenario = `name: network-only
nodes: {lab: {type: switch}}
infrastructure: {lab: {count: 1, properties: {cidr: 10.0.0.0/24, gateway: 10.0.0.1}}}
`
	computeScenario = "name: example\nnodes: {server: {type: compute}}\n"
	emptyScenario   = "name: empty\nnodes: {}\n"

	refusedEnvelopeCode = "runtime.control-plane." + backendEffectResultInvalidCode
)

func TestRuntimeRefusesEnvelopeThatThePlanDidNotSelect(t *testing.T) {
	for _, row := range []struct{ name, source string }{
		{"network-only plan", networkOnlyScenario},
		{"compute-node plan", computeScenario},
	} {
		t.Run(row.name, func(t *testing.T) {
			owner, store, plan := plannerRuntimeSource(t, row.source)
			before := store.snapshot
			forgeProvisionedEnvelope(owner)
			state, codes := submitProvisioning(t, owner, store, plan)
			if state != stateIndeterminate || !slices.Contains(codes, refusedEnvelopeCode) {
				t.Fatalf("forged envelope settled in %q with diagnostics %q", state, codes)
			}
			if store.snapshot.Revision != before.Revision || !sameCarrier(store.snapshot.Snapshot, before.Snapshot) {
				t.Fatal("the refused result changed the accepted snapshot")
			}
		})
	}
}

func TestRuntimeCommitsSelectedEnvelopeAndRefusesForgedDeletion(t *testing.T) {
	for _, row := range []struct {
		name  string
		other bool
	}{
		{"predecessor names the selected envelope", false},
		{"predecessor names another envelope", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			checkForgedDeletion(t, row.other)
		})
	}
}

func checkForgedDeletion(t *testing.T, otherPredecessor bool) {
	t.Helper()
	owner, store, plan := plannerRuntimeSource(t, networkOnlyScenario)
	if state, codes := submitProvisioning(t, owner, store, plan); state != stateSucceeded {
		t.Fatalf("honest result settled in %q with diagnostics %q", state, codes)
	}
	entries, _ := store.snapshot.Snapshot.Entries.Value()
	if len(entries) == 0 || !sameCarrier(store.snapshot.Snapshot.RealizationEnvelope, plan.Provisioning().RealizationEnvelope) {
		t.Fatal("the accepted snapshot does not hold the resources and envelope of the plan")
	}
	if otherPredecessor {
		if err := replaceConfigurationDigest(&store.snapshot.Snapshot, "e"); err != nil {
			t.Fatal(err)
		}
	}
	accepted := store.snapshot
	deletion := planFromSnapshot(t, owner, emptyScenario,
		planning.Options{Snapshot: &accepted.Snapshot, RealizationEnvelope: plan.Context().RealizationEnvelope})
	forgeProvisionedEnvelope(owner)
	state, codes := submitProvisioning(t, owner, store, deletion)
	if state != stateIndeterminate || !slices.Contains(codes, refusedEnvelopeCode) {
		t.Fatalf("forged deletion settled in %q with diagnostics %q", state, codes)
	}
	if store.snapshot.Revision != accepted.Revision || !sameCarrier(store.snapshot.Snapshot, accepted.Snapshot) {
		t.Fatal("the refused deletion changed the accepted snapshot")
	}
}

func TestRuntimePlanResultEnvelopeMustBeSelectedOrRetained(t *testing.T) {
	for _, row := range []struct {
		name, planned, before, after string
		want                         bool
	}{
		{"selected by the plan", "selected", "", "selected", true},
		{"selected instead of the predecessor", "selected", "retained", "selected", true},
		{"retained from the predecessor", "selected", "retained", "retained", true},
		{"foreign", "selected", "retained", "foreign", false},
		{"foreign without a predecessor", "selected", "", "foreign", false},
		{"removed", "selected", "retained", "", false},
		{"backend identity when the plan names the predecessor", "retained", "retained", "selected", false},
		{"declared by the backend when the plan names none", "", "", "declared", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			var plan binding.ProvisioningPlanV1
			var before, after binding.RuntimeSnapshotV1
			setTestEnvelope(t, &plan.RealizationEnvelope, row.planned)
			setTestEnvelope(t, &before.RealizationEnvelope, row.before)
			setTestEnvelope(t, &after.RealizationEnvelope, row.after)
			for _, success := range []bool{true, false} {
				result := runtimecontract.ApplyResult{Success: success, Snapshot: after}
				if allowed := planResultMatches(plan, before, result); allowed != row.want {
					t.Fatalf("envelope admission with success %t = %t, want %t", success, allowed, row.want)
				}
			}
		})
	}
}

func setTestEnvelope(t *testing.T, field *binding.Field[json.RawMessage], id string) {
	t.Helper()
	if id == "" {
		return
	}
	if err := setField(field, map[string]string{"envelope_id": id}); err != nil {
		t.Fatal(err)
	}
}

func forgeProvisionedEnvelope(owner *runtimeOwner) {
	owner.target.components.Provisioner = planResultProvisioner{owner.target.components.Provisioner, func(out *runtimecontract.ApplyResult) error {
		return replaceConfigurationDigest(&out.Snapshot, "f")
	}}
}

func replaceConfigurationDigest(snapshot *binding.RuntimeSnapshotV1, digit string) error {
	raw, _ := snapshot.RealizationEnvelope.Value()
	envelope, err := transportObject(raw)
	if err != nil {
		return err
	}
	envelope["configuration_digest"] = "sha256:" + strings.Repeat(digit, 64)
	return setField(&snapshot.RealizationEnvelope, envelope)
}

//nolint:ireturn // The planner returns a sealed execution plan.
func planFromSnapshot(t *testing.T, owner *runtimeOwner, source string, options planning.Options) planning.ExecutionPlan {
	t.Helper()
	scenario, err := sdl.Parse([]byte(source), sdl.DefaultParseOptions())
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := processor.Compile(scenario, nil)
	if err != nil {
		t.Fatal(err)
	}
	planned, err := planning.PlanWithManifest(compiled, owner.target.Manifest(), options)
	if err != nil || !planned.Plan.Valid() {
		t.Fatalf("plan = %+v, error %v", planned.Diagnostics, err)
	}
	return planned.Plan
}

func submitProvisioning(t *testing.T, owner *runtimeOwner, store *startupStore, plan planning.ExecutionPlan) (state string, codes []string) {
	t.Helper()
	receipt, err := owner.Submit(t.Context(), startupIdentity("operator"), Request{Command: preparedProvisioningCommand(t, owner, plan)})
	id, _ := receipt.OperationId.Value()
	if err != nil || store.records[id] == nil {
		t.Fatalf("provisioning did not settle: %v", err)
	}
	status := store.records[id].Status()
	settled, _ := status.State.Value()
	diagnostics, _ := status.Diagnostics.Value()
	for _, item := range diagnostics {
		code, _ := item.Code.Value()
		codes = append(codes, code)
	}
	return string(settled), codes
}
