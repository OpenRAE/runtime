package parity

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend"
	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/rae/implementations/go/processor"
	"github.com/OpenRAE/rae/implementations/go/processor/planning"
	"github.com/OpenRAE/rae/implementations/go/sdl"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/httpapi"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

// selectableProvisioner changes the provisioner configuration of a target.
type selectableProvisioner struct{ backend.Provisioner }

//nolint:ireturn // The runtime constructors return sealed interfaces.
func httpTeardownFixture(t *testing.T) (*httpapi.Handler, control.ControlPlane, control.Target, *selectableProvisioner) {
	t.Helper()
	provisioner := &selectableProvisioner{referenceProvisioner(t, "in-process-v1.json")}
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
	target, err := control.NewTarget(manifest, control.Components{Provisioner: provisioner, Orchestrator: orchestrator, Evaluator: evaluator})
	if err != nil {
		t.Fatal(err)
	}
	plane, err := control.New(target, control.Options{Store: store.NewMemory(), Clock: participantFixtureClock, Authority: participantFixtureAuthority{}})
	if err != nil {
		t.Fatal(err)
	}
	security := httpapi.DefaultSecurity()
	security.BearerTokens = map[string]httpapi.Principal{
		"operator": {Identity: "operator", TargetName: "stub", Roles: []httpapi.Role{httpapi.Operator}},
		"backend":  {Identity: "backend", TargetName: "stub", Roles: []httpapi.Role{httpapi.Backend}},
	}
	handler, err := httpapi.New(plane, httpapi.Options{Security: &security})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := handler.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return handler, plane, target, provisioner
}

func TestHTTPRefusedTeardownNamesTheEnvelopeMismatchToItsCaller(t *testing.T) {
	handler, plane, target, provisioner := httpTeardownFixture(t)
	envelope, err := participantFixtureEnvelope()
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, token, key string, body []byte) (int, string) {
		request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+token)
		if key != "" {
			request.Header.Set("Idempotency-Key", key)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	submit := func(source, token, key string) (int, string) {
		return call(http.MethodPost, "/operations/provisioning", token, key, httpPlanDocument(t, handler, plane, target, envelope, source))
	}

	if status, body := submit("name: example\nnodes: {server: {type: compute}}\n", "operator", "provision"); status != http.StatusOK {
		t.Fatalf("provisioning returned %d: %s", status, body)
	}
	provisioner.Provisioner = referenceProvisioner(t, "oci-container-v1.json")
	const teardown = "name: empty\nnodes: {}\n"
	if status, body := submit(teardown, "operator", "teardown"); status != http.StatusOK {
		t.Fatalf("the teardown returned %d: %s", status, body)
	}
	if status, body := call(http.MethodGet, "/snapshot", "operator", "", nil); status != http.StatusOK || !strings.Contains(body, `"status":"indeterminate"`) || strings.Contains(body, `"status":"applied"`) {
		t.Fatalf("the snapshot returned %d: %s", status, body)
	}
	for token, want := range map[string]string{
		"operator": `{"detail":"an unresolved teardown has a realization envelope mismatch"}`,
		"backend":  `{"detail":"operation conflict"}`,
	} {
		if status, body := submit(teardown, token, "teardown-second"); status != http.StatusConflict || body != want {
			t.Errorf("the second teardown of %s returned %d: %s", token, status, body)
		}
	}
}

//nolint:ireturn // The reference constructor returns the portable role interface.
func referenceProvisioner(t *testing.T, name string) backend.Provisioner {
	t.Helper()
	raw, err := os.ReadFile("../../../../.tools/fixtures/contracts/realization-envelopes/reference-emulation/" + name) // #nosec G304 -- The test selects fixed reference fixtures.
	if err != nil {
		t.Fatal(err)
	}
	var envelope binding.RealizationEnvelopeV1
	if err = json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	provisioner, err := stub.NewProvisionerWithConfiguration(stub.Configuration{Envelope: &envelope})
	if err != nil {
		t.Fatal(err)
	}
	return provisioner
}

// httpPlanDocument registers a plan against the current snapshot and gives its wire form.
func httpPlanDocument(t *testing.T, handler http.Handler, plane control.ControlPlane, target control.Target,
	envelope binding.RealizationEnvelopeV1, source string) []byte {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/snapshot", nil)
	request.Header.Set("Authorization", "Bearer operator")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var snapshot binding.RuntimeSnapshotV1
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	scenario, err := sdl.Parse([]byte(source), sdl.DefaultParseOptions())
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := processor.Compile(scenario, nil)
	if err != nil {
		t.Fatal(err)
	}
	planned, err := planning.PlanWithManifest(compiled, target.Manifest(), planning.Options{Snapshot: &snapshot, RealizationEnvelope: &envelope})
	if err != nil || !planned.Plan.Valid() {
		t.Fatalf("plan = %+v, error %v", planned.Diagnostics, err)
	}
	if _, err = plane.RegisterPlannerProducedPlan(t.Context(), planned.Plan); err != nil {
		t.Fatal(err)
	}
	document, err := json.Marshal(planned.Plan.Provisioning())
	if err != nil {
		t.Fatal(err)
	}
	return document
}
