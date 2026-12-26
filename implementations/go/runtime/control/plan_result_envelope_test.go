package control

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/digest"
	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/rae/implementations/go/contract/validation"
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
	refusedTeardownCode = "runtime.control-plane." + teardownEnvelopeMismatchCode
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
	deletion := teardownPlan(t, owner,
		planning.Options{Snapshot: &accepted.Snapshot, RealizationEnvelope: plan.Context().RealizationEnvelope})
	forgeProvisionedEnvelope(owner)
	state, codes := submitProvisioning(t, owner, store, deletion)
	if state != stateIndeterminate || !slices.Contains(codes, refusedTeardownCode) {
		t.Fatalf("forged deletion settled in %q with diagnostics %q", state, codes)
	}
	if store.snapshot.Revision != accepted.Revision+1 || !sameCarrier(store.snapshot.Snapshot, withIndeterminateEntries(t, accepted.Snapshot)) {
		t.Fatal("the refused deletion changed more than the status of the accepted entries")
	}
}

func withIndeterminateEntries(t *testing.T, snapshot binding.RuntimeSnapshotV1) map[string]any {
	t.Helper()
	document, err := transportObject(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := document["entries"].(map[string]any)
	if len(entries) == 0 {
		t.Fatal("the snapshot has no entries")
	}
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		entry[keyStatus] = stateIndeterminate
	}
	return document
}

func TestRuntimeMarksOnlyPlannedDeletionsOfARefusedTeardown(t *testing.T) {
	const entry = `{"address":"%s","domain":"provisioning","payload":{"size":9007199254740993},"resource_type":"node","status":"applied"}`
	entries := map[string]json.RawMessage{}
	for _, address := range []string{"deleted", "retained"} {
		entries[address] = json.RawMessage(strings.Replace(entry, "%s", address, 1))
	}
	var previous, result binding.RuntimeSnapshotV1
	var plan binding.ProvisioningPlanV1
	for _, err := range []error{
		setField(&previous.Entries, entries),
		setField(&plan.Operations, []map[string]string{{"address": "deleted", "action": actionDelete}, {"address": "absent", "action": actionDelete},
			{"address": "retained", "action": "update"}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	setTestEnvelope(t, &previous.RealizationEnvelope, "retained")
	setTestEnvelope(t, &plan.RealizationEnvelope, "retained")
	setTestEnvelope(t, &result.RealizationEnvelope, "foreign")
	generic := effectRefusal(stateIndeterminate, backendEffectResultInvalidCode, backendEffectResultInvalidMessage)

	teardown := effectRequest{plan: plan}
	settled := settleTeardown(t, previous, teardown, teardown.refusedEffect(previous, runtimecontract.ApplyResult{Success: true, Snapshot: result}, generic))
	if settled.applied == nil || settled.applied.Success || !slices.Equal(settled.applied.ChangedAddresses, []string{"deleted"}) {
		t.Fatalf("the refused teardown settled as %+v", settled)
	}
	marked, _ := settled.applied.Snapshot.Entries.Value()
	if want := strings.Replace(string(entries["deleted"]), "applied", stateIndeterminate, 1); string(marked["deleted"]) != want {
		t.Fatalf("the deleted entry became %s", marked["deleted"])
	}
	if len(marked) != 2 || string(marked["retained"]) != string(entries["retained"]) {
		t.Fatal("the refused teardown changed an entry that the plan does not delete")
	}

	refresh := effectRequest{plan: plan, materialization: &materializationPhase{refresh: true}}
	for name, row := range map[string]struct {
		effect effectRequest
		after  binding.RuntimeSnapshotV1
	}{
		"admitted envelope": {effectRequest{plan: plan}, previous},
		"no deletion":       {effectRequest{plan: binding.ProvisioningPlanV1{RealizationEnvelope: plan.RealizationEnvelope}}, result},
		"other domain":      {effectRequest{plan: binding.EvaluationPlanV1{}}, result},
		"inventory refresh": {refresh, result},
	} {
		if other := row.effect.refusedEffect(previous, runtimecontract.ApplyResult{Snapshot: row.after}, generic); !sameWire(other.diagnostics, generic.diagnostics) {
			t.Errorf("%s did not keep the generic refusal", name)
		}
	}
}

func TestRuntimeRefusesTeardownThatItCannotRecordAsIndeterminate(t *testing.T) {
	run := provisionedTeardown(t)
	owner, store, accepted := run.owner, run.store, run.store.snapshot
	deletion := run.deletion.Provisioning()
	intent, err := owner.requestCommitment(provisioningDomain, deletion, nil)
	if err != nil {
		t.Fatal(err)
	}
	effects := 0
	effect := effectRequest{kind: provisioningDomain, key: "native-teardown", commitment: intent, plan: deletion,
		apply: func(context.Context, binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
			effects++
			return runtimecontract.ApplyResult{}, invalidCommand()
		}}
	records := len(store.records)

	// The predecessor has the maximum size. The indeterminate status does not fit.
	padTestSnapshot(t, owner, &store.snapshot.Snapshot)
	full := store.snapshot
	_, _, err = owner.submitEffect(t.Context(), startupIdentity("operator"), effect)
	assertUnrecordableTeardown(t, err)
	owner.evidence, owner.generation = providerExecutionEvidence{}, 1
	installProviderResultBackend(t, owner, store, false)
	_, err = owner.submitProviderEffect(t.Context(), startupIdentity("operator"),
		effectRequest{kind: provisioningDomain, key: "provider-teardown", commitment: intent, plan: deletion})
	assertUnrecordableTeardown(t, err)
	if len(store.records) != records || effects != 0 || !sameWire(store.snapshot, full) {
		t.Fatalf("a refused teardown left %d new records after %d effects", len(store.records)-records, effects)
	}

	// The refusal of a new claim does not change the replay of a retained claim.
	store.snapshot = accepted
	first, _, err := owner.submitEffect(t.Context(), startupIdentity("operator"), effect)
	if err != nil || effects != 1 {
		t.Fatalf("the ordinary teardown returned %v after %d effects", err, effects)
	}
	store.snapshot = full
	replay, _, err := owner.submitEffect(t.Context(), startupIdentity("operator"), effect)
	if err != nil || effects != 1 || !sameCarrier(replay, first) {
		t.Fatalf("the replay returned %v after %d effects", err, effects)
	}
}

func assertUnrecordableTeardown(t *testing.T, err error) {
	t.Helper()
	refused, ok := errors.AsType[*fault.Error](err)
	if !ok || refused.Code() != "runtime-teardown-record-unavailable" {
		t.Fatalf("a teardown without room for an indeterminate result returned %v", err)
	}
}

func TestRuntimeRefusesResultThatCannotKeepAnIndeterminateEntry(t *testing.T) {
	owner, store, plan := plannerRuntimeSource(t, networkOnlyScenario)
	if state, codes := submitProvisioning(t, owner, store, plan); state != stateSucceeded {
		t.Fatalf("provisioning settled in %q with %q", state, codes)
	}
	var previous binding.RuntimeSnapshotV1
	if err := encodeTo(withIndeterminateEntries(t, store.snapshot.Snapshot), &previous); err != nil {
		t.Fatal(err)
	}
	next := store.snapshot.Snapshot
	padTestSnapshot(t, owner, &next)
	result := runtimecontract.ApplyResult{Success: true, Snapshot: next}
	if out := owner.admitEffectOutcome(t.Context(), store.snapshot.Snapshot, effectRequest{}, result); out.state != stateSucceeded {
		t.Fatalf("a result of the maximum size settled in %q with %v", out.state, out.diagnostics)
	}
	if out := owner.admitEffectOutcome(t.Context(), previous, effectRequest{}, result); out.state != stateIndeterminate || out.applied != nil {
		t.Fatalf("a result that cannot keep the indeterminate entry settled in %q", out.state)
	}
	// A new teardown refusal does not need the result, so its size has no effect.
	deletion := teardownPlan(t, owner,
		planning.Options{Snapshot: &previous, RealizationEnvelope: plan.Context().RealizationEnvelope}).Provisioning()
	if err := replaceConfigurationDigest(&result.Snapshot, "f"); err != nil {
		t.Fatal(err)
	}
	teardown := effectRequest{plan: deletion}
	out := settleTeardown(t, previous, teardown, owner.admitEffectOutcome(t.Context(), previous, teardown, result))
	if out.state != stateIndeterminate || out.diagnostics[0].Code != refusedTeardownCode || out.applied == nil || !sameCarrier(out.applied.Snapshot, previous) {
		t.Fatalf("the mismatched teardown settled in %q with %v", out.state, out.diagnostics)
	}
}

const uncertainAddress = "provision.node.uncertain"

// uncertainTestSnapshot has one entry with the status, or no entry without a status.
func uncertainTestSnapshot(t *testing.T, status string) binding.RuntimeSnapshotV1 {
	t.Helper()
	entries := map[string]any{}
	if status != "" {
		entries[uncertainAddress] = map[string]any{"address": uncertainAddress, "domain": provisioningDomain, "resource_type": "node",
			keyPayload: map[string]any{}, "ordering_dependencies": []any{}, "refresh_dependencies": []any{}, keyStatus: status}
	}
	var snapshot binding.RuntimeSnapshotV1
	if err := setField(&snapshot.SchemaVersion, "runtime-snapshot/v1"); err != nil {
		t.Fatal(err)
	}
	if err := setField(&snapshot.Entries, entries); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestRuntimeClearsAnIndeterminateEntryOnlyForAProvisioningChange(t *testing.T) {
	owner, _ := emptyOwner(t)
	provisioning := func(action string) any {
		var plan binding.ProvisioningPlanV1
		if err := setField(&plan.Operations, []map[string]string{{"address": uncertainAddress, "action": action}}); err != nil {
			t.Fatal(err)
		}
		return plan
	}
	reported := []string{uncertainAddress}
	for name, row := range map[string]struct {
		plan     any
		reported []string
		status   string
		want     string
		refused  bool
	}{
		"reported update":              {provisioning("update"), reported, "applied", "applied", false},
		"reported deletion":            {provisioning(actionDelete), reported, "", "", false},
		"unreported update":            {provisioning("update"), nil, "applied", stateIndeterminate, false},
		"unreported deletion":          {provisioning(actionDelete), nil, "", "", true},
		"claimed unchanged operation":  {provisioning(actionUnchanged), reported, "unchanged", stateIndeterminate, false},
		"claimed evaluation change":    {binding.EvaluationPlanV1{}, reported, "applied", stateIndeterminate, false},
		"claimed removal without plan": {nil, reported, "", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			next := uncertainTestSnapshot(t, row.status)
			established := effectRequest{plan: row.plan}.establishedAddresses(runtimecontract.ApplyResult{Snapshot: next, ChangedAddresses: row.reported})
			kept, _, err := owner.keepUncertainEntries(uncertainTestSnapshot(t, stateIndeterminate), next, established)
			if (err != nil) != row.refused {
				t.Fatalf("the result returned %v", err)
			}
			if err == nil && !sameCarrier(kept.Entries, uncertainTestSnapshot(t, row.want).Entries) {
				t.Fatalf("the entry did not become %q", row.want)
			}
		})
	}
}

const evaluationAddress = "evaluation.assertion.one"

// withTestEntry adds or replaces one entry of the snapshot.
func withTestEntry(t *testing.T, snapshot binding.RuntimeSnapshotV1, address, domain, resourceType, status string) binding.RuntimeSnapshotV1 {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"address": address, "domain": domain, "resource_type": resourceType,
		keyPayload: map[string]any{}, "ordering_dependencies": []any{}, "refresh_dependencies": []any{}, keyStatus: status})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := snapshot.Entries.Value()
	entries = maps.Clone(entries)
	entries[address] = raw
	if err := setField(&snapshot.Entries, entries); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestRuntimeProtectsOnlyIndeterminateProvisioningEntries(t *testing.T) {
	marked := uncertainTestSnapshot(t, stateIndeterminate)
	for action, next := range map[string]binding.RuntimeSnapshotV1{
		"update":     withTestEntry(t, marked, evaluationAddress, evaluationDomain, "assertion", "ready"),
		actionDelete: marked,
	} {
		t.Run(action, func(t *testing.T) {
			owner, store := emptyOwner(t)
			store.snapshot.Snapshot = withTestEntry(t, marked, evaluationAddress, evaluationDomain, "assertion", stateIndeterminate)
			before := store.snapshot
			var plan binding.EvaluationPlanV1
			if err := setField(&plan.Operations, []map[string]any{{"address": evaluationAddress, "action": action, "resource_type": "assertion",
				keyPayload: map[string]any{}, "ordering_dependencies": []any{}, "refresh_dependencies": []any{}}}); err != nil {
				t.Fatal(err)
			}
			out := owner.admitEffectOutcome(t.Context(), before.Snapshot, effectRequest{plan: plan},
				runtimecontract.ApplyResult{Success: true, Snapshot: next, ChangedAddresses: []string{evaluationAddress}})
			if out.state != stateSucceeded {
				t.Fatalf("the evaluation settled in %q with %v", out.state, out.diagnostics)
			}
			record := pendingStore(t, stateRunning).records[interruptedID]
			store.records[interruptedID] = record
			if _, err := owner.commit(t.Context(), before, record, out); err != nil || !sameCarrier(store.snapshot.Snapshot.Entries, next.Entries) {
				t.Fatalf("the evaluation commit returned %v", err)
			}
		})
	}
}

func TestRuntimeRefusesADifferentResourceForAnIndeterminateEntry(t *testing.T) {
	owner, _ := emptyOwner(t)
	marked := uncertainTestSnapshot(t, stateIndeterminate)
	for name, next := range map[string]binding.RuntimeSnapshotV1{
		"domain":        withTestEntry(t, marked, uncertainAddress, evaluationDomain, "node", stateIndeterminate),
		"resource type": withTestEntry(t, marked, uncertainAddress, provisioningDomain, "network", stateIndeterminate),
	} {
		if _, _, err := owner.keepUncertainEntries(marked, next, nil); err == nil {
			t.Errorf("a result changed the %s of an indeterminate entry", name)
		}
	}
}

func TestRuntimeInventoryKeepsAnIndeterminateEntry(t *testing.T) {
	var fixtures []materializationInventoryFixture
	readMaterializationFixture(t, "../../../../.tools/fixtures/implementations/go/contract/admission/testdata/materialization-inventory.json", &fixtures)
	initial := fixtures[0]
	const host, worker = "provision.node.host", "provision.node.worker"
	for _, snapshot := range []*binding.RuntimeSnapshotV1{&initial.Actual, &initial.Predecessor} {
		if err := setField(&snapshot.SchemaVersion, "runtime-snapshot/v1"); err != nil {
			t.Fatal(err)
		}
	}
	previous := initial.Actual
	marked := withIndeterminateEntries(t, initial.Actual)
	accepted, _ := marked["entries"].(map[string]any)
	for _, entry := range accepted {
		entry, _ := entry.(map[string]any)
		entry["profile_bindings"] = []any{} // An accepted predecessor contains this default.
	}
	if err := encodeTo(marked, &previous); err != nil {
		t.Fatal(err)
	}
	validator, err := contractOwner()
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := validator.Validate("realization-envelope-v1", initial.Envelope, snapshotLimits(), nil)
	if err != nil {
		t.Fatal(err)
	}
	record := fixtures[1].Retained[0].Record
	unchanged := initial.Plan
	setPlannedAction(t, &unchanged, actionUnchanged)
	rebindInventoryExecution(t, validator, &initial, &record, unchanged, previous)
	compiler := materializationCompilerFixture{initial.Original, initial.Current}
	owner, _ := emptyOwner(t)
	owner.target.manifest = initial.Manifest
	owner.materialization = materializationOwner{compiler: compiler, archive: &materializationArchiveFixture{record: record},
		inventory: runtimeInventoryFixture{materializationCompilerFixture: compiler, envelope: envelope}}
	submission, err := runtimecontract.NewMaterializationSubmission([]byte(initial.Submission))
	if err != nil {
		t.Fatal(err)
	}
	effect := effectRequest{plan: initial.Plan, materialization: &materializationPhase{contract: "provisioning-plan-v1", required: true, inventory: true}}
	proposal := runtimecontract.ApplyResult{Success: true, Snapshot: initial.Actual, MaterializationAttestation: &submission}
	out := owner.admitEffectOutcome(t.Context(), previous, effect, proposal)
	if out.state != stateSucceeded {
		t.Fatalf("inventory settled in %q with %v", out.state, out.diagnostics)
	}
	entries, _ := out.applied.Snapshot.Entries.Value()
	if !uncertainResourceOf(entries[host]).uncertain() || entries[worker] == nil {
		t.Fatalf("inventory recorded %s and worker %s", entries[host], entries[worker])
	}
	if changed := out.applied.ChangedAddresses; slices.Contains(changed, host) || !slices.Contains(changed, worker) {
		t.Fatalf("inventory reported the changes %q", changed)
	}
}

func setPlannedAction(t *testing.T, plan *binding.ProvisioningPlanV1, action string) {
	t.Helper()
	operations, _ := plan.Operations.Value()
	operations = slices.Clone(operations)
	for index := range operations {
		if err := setField(&operations[index].Action, action); err != nil {
			t.Fatal(err)
		}
	}
	if err := setField(&plan.Operations, operations); err != nil {
		t.Fatal(err)
	}
}

// rebindInventoryExecution makes the report name the plan and the predecessor of the execution.
func rebindInventoryExecution(t *testing.T, validator *admission.Validator, initial *materializationInventoryFixture, record *binding.MaterializationArchiveRecordV1,
	plan binding.ProvisioningPlanV1, previous binding.RuntimeSnapshotV1) {
	t.Helper()
	originalPlan, originalPredecessor, err := admission.BackendPreparationCommitments(validator, initial.Plan, initial.Predecessor)
	if err != nil {
		t.Fatal(err)
	}
	reboundPlan, reboundPredecessor, err := admission.BackendPreparationCommitments(validator, plan, previous)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(initial.Submission, originalPlan) || !strings.Contains(initial.Submission, originalPredecessor) {
		t.Fatal("the report does not name its plan and predecessor")
	}
	rebound := strings.NewReplacer(originalPlan, reboundPlan, originalPredecessor, reboundPredecessor)
	initial.Plan, initial.Submission = plan, rebound.Replace(initial.Submission)
	initial.Current.SourceSHA256 = digest.SHA256([]byte(initial.Submission))
	for _, document := range []*json.RawMessage{&initial.Current.Document, &initial.Current.FullDocument} {
		*document = []byte(rebound.Replace(string(*document)))
	}
	rebindFixtureArchiveBytes(t, record, initial.Submission)
	identity, err := commitmentOf(map[string]any{"profile": "raes-sdl-materialized/v1", "scenario": initial.Current.Document})
	if err != nil {
		t.Fatal(err)
	}
	reference, _ := record.Reference.Value()
	for _, bindErr := range []error{setField(&reference.RefDigest, identity), setField(&record.Reference, reference)} {
		if bindErr != nil {
			t.Fatal(bindErr)
		}
	}
}

type uncertainObservationSource struct {
	observationSource

	seen binding.RuntimeSnapshotV1
}

func (source *uncertainObservationSource) Collect(ctx context.Context, request ObservationRequest) ([]any, error) {
	source.seen = request.Snapshot
	return source.observationSource.Collect(ctx, request)
}

func TestRuntimeObservationSeesTheCommittedIndeterminateEntry(t *testing.T) {
	owner, store, plan := plannerRuntimeSource(t, networkOnlyScenario)
	if state, codes := submitProvisioning(t, owner, store, plan); state != stateSucceeded {
		t.Fatalf("provisioning settled in %q with %q", state, codes)
	}
	live := store.snapshot.Snapshot
	uncertain := withIndeterminateEntries(t, live)
	if err := encodeTo(uncertain, &store.snapshot.Snapshot); err != nil {
		t.Fatal(err)
	}
	source := &uncertainObservationSource{}
	owner.target.observation = source
	capabilities, manifest := testObservationPolicy()
	steps, err := owner.observationSteps([]any{observationDemand(t)}, validation.Value{}, capabilities, manifest, false)
	if err != nil {
		t.Fatal(err)
	}
	receipt, _, err := owner.submitEffect(t.Context(), startupIdentity("operator"), effectRequest{
		kind: provisioningDomain, commitment: requestCommitment{valueFree: digest.SHA256([]byte("uncertain observation"))}, observations: steps,
		apply: func(context.Context, binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
			return runtimecontract.ApplyResult{Success: true, Snapshot: live}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := receipt.OperationId.Value()
	if state, _ := store.records[id].Status().State.Value(); string(state) != stateSucceeded {
		t.Fatalf("the operation settled in %q", state)
	}
	if !sameCarrier(source.seen, uncertain) || !sameCarrier(store.snapshot.Snapshot, uncertain) {
		t.Fatal("the observation source and the commit did not get the indeterminate entries")
	}
}

// padTestSnapshot extends one entry until the snapshot has the maximum accepted size.
func padTestSnapshot(t *testing.T, owner *runtimeOwner, snapshot *binding.RuntimeSnapshotV1) {
	t.Helper()
	document, err := json.Marshal(*snapshot)
	if err != nil {
		t.Fatal(err)
	}
	space := snapshotLimits().MaxBytes - len(document)
	const margin = 1024 // The runtime also counts fields that the document does not show.
	excess := sort.Search(margin, func(trim int) bool {
		_, sizeErr := owner.checkedSnapshot(paddedTestSnapshot(t, *snapshot, space-trim))
		return sizeErr == nil
	})
	if excess == margin {
		t.Fatal("the snapshot does not fit")
	}
	*snapshot = paddedTestSnapshot(t, *snapshot, space-excess)
}

func paddedTestSnapshot(t *testing.T, snapshot binding.RuntimeSnapshotV1, space int) binding.RuntimeSnapshotV1 {
	t.Helper()
	entries, _ := snapshot.Entries.Value()
	entries = maps.Clone(entries)
	address := slices.Sorted(maps.Keys(entries))[0]
	var entry map[string]any
	if err := json.Unmarshal(entries[address], &entry); err != nil {
		t.Fatal(err)
	}
	padding := make([]string, 9) // One string has a limit of 1 MiB.
	for i := range padding {
		size := space / (len(padding) - i)
		padding[i] = strings.Repeat("x", size)
		space -= size
	}
	payload, _ := entry[keyPayload].(map[string]any)
	payload["padding"] = padding
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	entries[address] = raw
	if err = setField(&snapshot.Entries, entries); err != nil {
		t.Fatal(err)
	}
	return snapshot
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
func teardownPlan(t *testing.T, owner *runtimeOwner, options planning.Options) planning.ExecutionPlan {
	t.Helper()
	scenario, err := sdl.Parse([]byte(emptyScenario), sdl.DefaultParseOptions())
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
