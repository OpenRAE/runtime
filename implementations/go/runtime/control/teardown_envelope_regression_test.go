package control_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend"
	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/rae/implementations/go/contract/diagnostic"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/rae/implementations/go/processor"
	"github.com/OpenRAE/rae/implementations/go/processor/planning"
	"github.com/OpenRAE/rae/implementations/go/sdl"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

const (
	teardownResource  = "provision.node.server"
	teardownScenario  = "name: example\nnodes: {server: {type: compute}}\n"
	teardownEmpty     = "name: empty\nnodes: {}\n"
	teardownMismatch  = "teardown-realization-envelope-mismatch"
	teardownUncertain = "indeterminate"
)

func TestRegressionRefusedTeardownEnvelope(t *testing.T) {
	run := newTeardownRun(t)
	if state, codes := run.apply(t, teardownScenario, "provision"); state != "succeeded" {
		t.Fatalf("provisioning settled in %q with %q", state, codes)
	}

	// The real reference provisioner deletes the resource, then returns its own envelope.
	run.provisioner.Provisioner = run.foreign
	run.provisioner.notices = 1024
	state, codes := run.apply(t, teardownEmpty, "teardown")
	run.checkRefusal(t, state, codes)
	if run.provisioner.applies != 2 || run.provisioner.retained {
		t.Fatalf("the provisioner applied %d plans and retained the resource: %t", run.provisioner.applies, run.provisioner.retained)
	}

	// A second teardown before resolution names the mismatch and has no effect.
	_, err := run.submit(t, teardownEmpty, "teardown-blocked")
	if err == nil || !strings.Contains(err.Error(), teardownMismatch) || run.provisioner.applies != 2 {
		t.Fatalf("the second teardown returned %v after %d effects", err, run.provisioner.applies)
	}

	// Resolution does not record the resource as live again.
	run.resolve(t, "resolve-first")
	if status := run.resourceStatus(t); status != teardownUncertain {
		t.Fatalf("the resolved snapshot records status %q", status)
	}

	// An unchanged operation has no effect, so it does not establish the resource.
	run.provisioner.Provisioner, run.provisioner.notices = run.selected, 0
	if state, codes = run.apply(t, teardownScenario, "retain"); state != "succeeded" {
		t.Fatalf("the unchanged plan settled in %q with %q", state, codes)
	}
	if status := run.resourceStatus(t); status != teardownUncertain {
		t.Fatalf("the unchanged plan records status %q", status)
	}
	run.provisioner.Provisioner = run.foreign
	state, codes = run.apply(t, teardownEmpty, "teardown-again")
	run.checkRefusal(t, state, codes)

	// A provisioner with the selected envelope completes the teardown.
	run.resolve(t, "resolve-second")
	run.provisioner.Provisioner = run.selected
	if state, codes := run.apply(t, teardownEmpty, "teardown-selected"); state != "succeeded" {
		t.Fatalf("the matching teardown settled in %q with %q", state, codes)
	}
	if status := run.resourceStatus(t); status != "" {
		t.Fatalf("the completed teardown retained the resource with status %q", status)
	}
}

type teardownRun struct {
	plane             control.ControlPlane
	target            control.Target
	provisioner       *teardownProvisioner
	selected, foreign backend.Provisioner
	envelope          binding.RealizationEnvelopeV1
	refused           string
}

func newTeardownRun(t *testing.T) *teardownRun {
	t.Helper()
	run := &teardownRun{}
	var other binding.RealizationEnvelopeV1
	run.envelope, run.selected = teardownReference(t, "in-process-v1.json")
	other, run.foreign = teardownReference(t, "oci-container-v1.json")
	if first, _ := run.envelope.Digest.Value(); first == teardownDigest(other) {
		t.Fatal("the reference envelopes are equal")
	}
	run.provisioner = &teardownProvisioner{Provisioner: run.selected}
	manifest, err := stub.Manifest(stub.Options{WithOrchestrator: true, WithEvaluator: true, WithRealizationEnvelope: true})
	if err != nil {
		t.Fatal(err)
	}
	orchestrator, err := stub.NewOrchestrator()
	if err != nil {
		t.Fatal(err)
	}
	evaluator, err := stub.NewEvaluator()
	if err != nil {
		t.Fatal(err)
	}
	run.target, err = control.NewTarget(manifest, control.Components{Provisioner: run.provisioner, Orchestrator: orchestrator, Evaluator: evaluator})
	if err != nil {
		t.Fatal(err)
	}
	run.plane, err = control.New(run.target, control.Options{Profile: profile.P0, Store: store.NewMemory(), Authority: teardownAuthority{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := run.plane.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return run
}

func teardownDigest(envelope binding.RealizationEnvelopeV1) string {
	value, _ := envelope.Digest.Value()
	return value
}

//nolint:ireturn // The reference constructor returns the portable role interface.
func teardownReference(t *testing.T, name string) (binding.RealizationEnvelopeV1, backend.Provisioner) {
	t.Helper()
	raw, err := os.ReadFile("testdata/teardown-envelopes/" + name) // #nosec G304 -- The test selects fixed reference envelopes.
	if err != nil {
		t.Fatal(err)
	}
	var envelope binding.RealizationEnvelopeV1
	if decodeErr := json.Unmarshal(raw, &envelope); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	provisioner, err := stub.NewProvisionerWithConfiguration(stub.Configuration{Envelope: &envelope})
	if err != nil {
		t.Fatal(err)
	}
	return envelope, provisioner
}

func (run *teardownRun) submit(t *testing.T, source, key string) (string, error) {
	t.Helper()
	scenario, err := sdl.Parse([]byte(source), sdl.DefaultParseOptions())
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := processor.Compile(scenario, nil)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := run.plane.Snapshot(t.Context(), teardownOperator{})
	if err != nil {
		t.Fatal(err)
	}
	planned, err := planning.PlanWithManifest(compiled, run.target.Manifest(),
		planning.Options{Snapshot: &accepted.Snapshot, RealizationEnvelope: &run.envelope})
	if err != nil || !planned.Plan.Valid() {
		t.Fatalf("plan = %+v, error %v", planned.Diagnostics, err)
	}
	registered, err := run.plane.RegisterPlannerProducedPlan(t.Context(), planned.Plan)
	if err != nil {
		t.Fatal(err)
	}
	command, err := control.PlanCommand(registered, control.Provisioning, false)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := run.plane.Submit(t.Context(), teardownOperator{}, control.Request{Command: command, IdempotencyKey: key})
	id, _ := receipt.OperationId.Value()
	return id, err
}

func (run *teardownRun) apply(t *testing.T, source, key string) (settled string, codes []string) {
	t.Helper()
	id, err := run.submit(t, source, key)
	if err != nil {
		t.Fatal(err)
	}
	run.refused = id
	status, err := run.plane.Operation(t.Context(), teardownOperator{}, id)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := status.State.Value()
	diagnostics, _ := status.Diagnostics.Value()
	for _, item := range diagnostics {
		code, _ := item.Code.Value()
		codes = append(codes, code)
	}
	return string(state), codes
}

func (run *teardownRun) checkRefusal(t *testing.T, state string, codes []string) {
	t.Helper()
	if state != teardownUncertain {
		t.Fatalf("the refused teardown settled in %q with %q", state, codes)
	}
	if status := run.resourceStatus(t); status != teardownUncertain {
		t.Errorf("the snapshot records the deleted resource with status %q", status)
	}
	if !slices.Contains(codes, "runtime.control-plane."+teardownMismatch) {
		t.Errorf("the refused teardown reported %q", codes)
	}
	if t.Failed() {
		t.FailNow()
	}
}

func (run *teardownRun) resolve(t *testing.T, key string) {
	t.Helper()
	_, err := run.plane.ResolveIndeterminateOperation(t.Context(), teardownOperator{},
		control.ResolutionRequest{OperationID: run.refused, Disposition: control.AcceptCurrentSnapshot, IdempotencyKey: key})
	if err != nil {
		t.Fatal(err)
	}
}

// resourceStatus gives the recorded status, or an empty string without an entry.
func (run *teardownRun) resourceStatus(t *testing.T) string {
	t.Helper()
	accepted, err := run.plane.Snapshot(t.Context(), teardownOperator{})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := accepted.Snapshot.Entries.Value()
	if entries[teardownResource] == nil {
		return ""
	}
	var entry struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(entries[teardownResource], &entry); err != nil {
		t.Fatal(err)
	}
	return entry.Status
}

// teardownProvisioner records the results of the reference provisioner.
type teardownProvisioner struct {
	backend.Provisioner

	applies, notices int
	retained         bool
}

func (p *teardownProvisioner) Validate(ctx context.Context, plan binding.ProvisioningPlanV1) ([]diagnostic.Diagnostic, error) {
	findings, err := p.Provisioner.Validate(ctx, plan)
	notice := diagnostic.Diagnostic{Code: "stub.advice", Domain: "runtime", Address: "/stub", Message: "Advice.", Severity: "warning"}
	return append(findings, slices.Repeat([]diagnostic.Diagnostic{notice}, p.notices)...), err
}

func (p *teardownProvisioner) Apply(ctx context.Context, plan binding.ProvisioningPlanV1, previous binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
	result, err := p.Provisioner.Apply(ctx, plan, previous)
	entries, _ := result.Snapshot.Entries.Value()
	p.applies, p.retained = p.applies+1, entries[teardownResource] != nil
	return result, err
}

type teardownOperator struct{}

func (teardownOperator) ActorRef() string  { return "operator" }
func (teardownOperator) ScopeRef() string  { return "role:operator" }
func (teardownOperator) TargetRef() string { return "target:stub" }

type teardownAuthority struct{}

func (teardownAuthority) Authorize(context.Context, control.Identity, string, string) error {
	return nil
}
