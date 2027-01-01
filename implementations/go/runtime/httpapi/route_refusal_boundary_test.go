package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
)

func TestParticipantRoutesRefuseMissingAudienceAndInvalidAddresses(t *testing.T) {
	routes := participantRoutes()
	for _, key := range []string{"/status", "/context", "/episodes/{episode_id}/history"} {
		run := routes["GET "+participantPath+key]
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/participants/p?view_ref=view", nil)
		request.SetPathValue("participant_address", "participants.agent")
		_, _, status, err := run(routeContext{governedViews: true}, request, nil)
		if err != nil || status != http.StatusForbidden {
			t.Fatal("missing audience acquired a participant view", status, err)
		}
		request.SetPathValue("participant_address", "../outside")
		_, _, status, err = run(routeContext{}, request, nil)
		if err != nil || status != http.StatusNotFound {
			t.Fatal("invalid address reached the participant service", status, err)
		}
	}
}

func TestParticipantHTTPStatusKeepsIntegrityAndServerFailuresDistinct(t *testing.T) {
	err := fault.New(fault.EvidenceIntegrity, "synthetic-integrity-failure", nil)
	if status, out := participantRuntimeStatus(err, 422); status != 409 || out != nil {
		t.Fatal("integrity failure lost conflict status")
	}
	err = fault.New(fault.Authorization, "synthetic-authorization-failure", nil)
	if status, out := participantCancellationHTTPStatus(err); status != 404 || out != nil {
		t.Fatal("cancellation disclosed an inaccessible operation")
	}
	err = fault.New(fault.Operational, "synthetic-read-failure", nil)
	if status, out := participantRefusalStatus(err); status != 503 || out != nil {
		t.Fatal("read failure did not report unavailability")
	}
	foreign := errors.New("synthetic internal failure")
	if status, out := participantRuntimeStatus(fault.New(fault.Category(255), "synthetic-definition-failure", nil), 422); status != 0 || out == nil {
		t.Fatal("unexpected category acquired a public status")
	}
	if _, _, status, out := auditedParticipantRead(routeContext{}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), "read", new(binding.ParticipantStatusViewV1), 0, nil); status != 500 || out == nil {
		t.Fatal("unrecorded read succeeded")
	}
	route := injectRead(func(control.ControlPlane, context.Context, control.Identity, string) (*binding.ParticipantInjectDeliveryV1, error) {
		return nil, foreign
	})
	if _, _, status, out := route(routeContext{}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), nil); status != 0 || !errors.Is(out, foreign) {
		t.Fatal("unclassified inject read failure lost its internal error")
	}
}

func TestEpisodeDecoderRejectsWrongValuesAndUnknownActions(t *testing.T) {
	if body, err := decodeEpisodeHTTPBody(nil); err != nil || len(body) != 0 {
		t.Fatal("empty body lost its documented defaults")
	}
	for _, raw := range []string{`{"detail":true}`, `{"terminal_reason":null}`, `{"unknown":true}`} {
		body, err := decodeEpisodeHTTPBody([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, status := participantEpisodeInput("terminate", "participants.agent", body); status != 422 {
			t.Fatal("invalid termination body was admitted", raw, status)
		}
	}
	if _, status := participantEpisodeInput("unknown", "participants.agent", map[string]json.RawMessage{}); status != 404 {
		t.Fatal("unknown episode action was dispatched")
	}
	for _, raw := range []string{`{"episode_id":false}`, `{"reason":null}`, `{"unknown":true}`} {
		body, err := decodeEpisodeHTTPBody([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, status := participantEpisodeInput("initialize", "participants.agent", body); status != 422 {
			t.Fatal("invalid initialization body was admitted", raw, status)
		}
	}
}

type unavailableStopPlane struct{ control.ControlPlane }

func (*unavailableStopPlane) StopAdmission(context.Context, control.Identity) error {
	return fault.New(fault.Operational, "synthetic-stop-failure", nil)
}

func TestRuntimeRouteRefusalsDoNotGrantWorkerAuthority(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/operations/operation", nil)
	request.SetPathValue("operation_id", "operation")
	if _, _, status, err := stopExecution(routeContext{plane: new(unavailableStopPlane)}, request, nil); status != 503 || err != nil {
		t.Fatal("failed stop acquired successful status")
	}
	if sha256Digest("") || sha256Digest("sha256:"+strings.Repeat("z", 64)) {
		t.Fatal("invalid digest syntax was accepted")
	}
	grant := controlGrant(execution.ControlDeliveryGrant{})
	if grant == nil {
		t.Fatal("empty control grant lost its response envelope")
	}
	if _, _, status, err := cancelWorkflow(routeContext{}, request, []byte(`{"unexpected":true}`)); status != 422 || err != nil {
		t.Fatal("invalid cancellation body was dispatched")
	}
	if _, _, status, err := cancelWorkflow(routeContext{}, request, []byte(`{"run_id":"run"}`)); status != 409 || err != nil {
		t.Fatal("unbound cancellation acquired authority", status, err)
	}
}

func TestCancellationRunRequiresNativeOwner(t *testing.T) {
	for _, value := range []any{true, "run"} {
		var body binding.WorkflowCancellationRequestV1
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err = body.RunId.UnmarshalJSON(raw); err != nil {
			t.Fatal(err)
		}
		matches, err := cancellationRunMatches(nil, body)
		if matches || value == "run" && err == nil {
			t.Fatal("unbound run acquired cancellation authority", value, err)
		}
	}
}

type unavailableReadPlane struct {
	control.ControlPlane

	err error
}

func (p unavailableReadPlane) InjectArtifact(context.Context, control.Identity, string, string) ([]byte, bool, error) {
	return []byte("fixture artifact"), true, p.err
}
func (p unavailableReadPlane) ParticipantExecutionState(context.Context, control.Identity, string) (binding.ParticipantExecutionServiceStateV1, int64, error) {
	return binding.ParticipantExecutionServiceStateV1{}, 0, p.err
}
func (p unavailableReadPlane) Operation(context.Context, control.Identity, string) (binding.OperationStatusV1, error) {
	return binding.OperationStatusV1{}, nil
}

func TestHTTPReadFailuresKeepTheirPublicRefusalAndAuditRules(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	for _, category := range []fault.Category{fault.Authorization, fault.Operational} {
		plane := unavailableReadPlane{err: fault.New(category, "synthetic-read-failure", nil)}
		expected := 403
		if category == fault.Operational {
			expected = 503
		}
		if _, _, status, err := executionState(routeContext{plane: plane}, request, nil); status != expected || err != nil {
			t.Fatal("execution read lost its refusal category", status, err)
		}
	}
	if _, _, status, err := injectArtifact(routeContext{plane: unavailableReadPlane{}}, request, nil); status != 200 || err != nil {
		t.Fatal("available artifact did not keep its status", status, err)
	}
	if _, _, status, err := readOperation(routeContext{plane: unavailableReadPlane{}}, request, nil); status != 500 || err == nil {
		t.Fatal("unrecorded operation read was accepted")
	}
	if _, _, status, err := readApparatus(routeContext{}, request, nil); status != 500 || err == nil {
		t.Fatal("unrecorded apparatus read was accepted")
	}
	var snapshot binding.RuntimeSnapshotV1
	if err := snapshot.Metadata.UnmarshalJSON([]byte(`{"invalid":null}`)); err != nil {
		t.Fatal(err)
	}
	metadata, _ := snapshot.Metadata.Value()
	metadata["invalid"] = json.RawMessage(`{`)
	if _, err := snapshotResponse(snapshot); err == nil {
		t.Fatal("unreadable snapshot acquired an HTTP projection")
	}
}

func TestHTTPBodyAndControlBindingFailuresStopBeforeRuntimeCalls(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/participants/p/episodes/initialize", nil)
	if _, _, status, err := participantControl(routeContext{}, request, []byte(strings.Repeat(" ", 256<<10+1))); status != 413 || err != nil {
		t.Fatal("oversized control body reached runtime")
	}
	if _, _, status, err := participantEpisode(routeContext{}, request, []byte(`{`)); status != 422 || err != nil {
		t.Fatal("malformed episode body reached runtime")
	}
	if _, status := participantEpisodeReplacement("reset", "p", map[string]json.RawMessage{"reason": json.RawMessage(`false`)}); status != 422 {
		t.Fatal("invalid reset reason was admitted")
	}
	raw, readErr := os.ReadFile("../../../../.tools/fixtures/contracts/fixtures/control-plane/participant-inject-application-v1/valid/basic.json")
	if readErr != nil {
		t.Fatal(readErr)
	}
	request.Header.Set(idempotencyKeyHeader, "different")
	if _, _, status, err := participantRoutes()["POST /injects/deliver"](routeContext{}, request, raw); status != 409 || err != nil {
		t.Fatal("conflicting retry key reached runtime", status, err)
	}
	var wrongTarget bool
	if status, err := decodePortableBody(raw, "participant-inject-application-v1", &wrongTarget); status != 0 || err == nil {
		t.Fatal("carrier type mismatch acquired portable admission")
	}
}

func TestHTTPControlBindingsRequireThePathOperation(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	raw, readErr := os.ReadFile("../../../../.tools/fixtures/contracts/fixtures/control-plane/backend-operation-control-v1/valid/cancel-race-01.json")
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, call := range []routeFunc{submitControl, recordObservation} {
		request.SetPathValue("operation_id", "different")
		if _, _, status, err := call(routeContext{}, request, raw); status != 409 || err != nil {
			t.Fatal("foreign control binding reached runtime", status, err)
		}
	}
	var command binding.BackendOperationControlV1
	if err := json.Unmarshal(raw, &command); err != nil {
		t.Fatal(err)
	}
	bound, _ := command.Binding.Value()
	id, _ := bound.OperationId.Value()
	request.SetPathValue("operation_id", id)
	if _, _, status, err := recordObservation(routeContext{}, request, raw); status != 409 || err != nil {
		t.Fatal("unbound observation acquired worker authority", status, err)
	}
}

type refusingCommandPlane struct {
	control.ControlPlane

	err       error
	submitted []control.Request
}

func (p *refusingCommandPlane) Submit(_ context.Context, _ control.Identity, request control.Request) (binding.OperationReceiptV1, error) {
	p.submitted = append(p.submitted, request)
	return binding.OperationReceiptV1{}, p.err
}

func TestCommandResultSubmitsOnlyABuiltCommand(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	request.Header.Set(idempotencyKeyHeader, "retry-key")
	refused := fault.New(fault.NotFound, "synthetic-refusal", nil)

	plane := new(refusingCommandPlane)
	if _, _, status, err := (routeContext{plane: plane}).commandResult(request, nil, refused, participantConflictStatus); status != 404 || err != nil || len(plane.submitted) != 0 {
		t.Fatal("refused command reached runtime", status, err)
	}
	if _, _, status, err := (routeContext{plane: plane}).commandResult(request, nil, nil, participantConflictStatus); status != 200 || err != nil {
		t.Fatal("accepted command lost its status", status, err)
	}
	if len(plane.submitted) != 1 || plane.submitted[0].IdempotencyKey != "retry-key" {
		t.Fatal("command lost its retry key")
	}
	plane.err = refused
	if _, _, status, err := (routeContext{plane: plane}).commandResult(request, nil, nil, participantConflictStatus); status != 404 || err != nil {
		t.Fatal("submission refusal lost its status", status, err)
	}
}

func TestResolutionStatusHidesInaccessibleOperations(t *testing.T) {
	for _, row := range []struct {
		err    error
		status int
	}{
		{nil, 200},
		{fault.New(fault.NotFound, "synthetic-refusal", nil), 404},
		{fault.New(fault.Authorization, "synthetic-refusal", nil), 404},
		{fault.New(fault.Operational, "synthetic-refusal", nil), 409},
		{errors.New("synthetic internal failure"), 409},
	} {
		if status, err := resolutionStatus(row.err); status != row.status || err != nil {
			t.Fatal("resolution refusal changed its status", row.err, status, err)
		}
	}
	if status, err := resolutionStatus(context.DeadlineExceeded); status != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("expired budget acquired a refusal status", status, err)
	}
}
