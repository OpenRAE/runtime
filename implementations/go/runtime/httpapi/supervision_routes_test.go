package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
)

func TestWithWorkerRefusesAnUnauthorizedReaderBeforeCallingWorker(t *testing.T) {
	handler := admissionTestHandler(t)
	principal := Principal{Identity: "reader", TargetName: "stub", Roles: []Role{Auditor}}
	identity := requestIdentity{principal: principal, scopes: principalScopes(principal)}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/operations/hidden/invocation", nil)
	request.SetPathValue("operation_id", "hidden")
	calls := 0
	body, revision, status, err := withWorker(routeContext{plane: handler.state.plane, identity: identity}, request,
		func(execution.WorkerAuthority, execution.EngineReference) (any, error) {
			calls++
			return "worker was called", nil
		})
	if err != nil || status != http.StatusNotFound || calls != 0 || body != nil || revision != "" {
		t.Fatalf("worker refusal: status=%d calls=%d body=%v revision=%q error=%v", status, calls, body, revision, err)
	}
}

type progressRecordingPlane struct {
	control.ControlPlane

	calls     int
	reference execution.RuntimeSequenceReference
}

func (p *progressRecordingPlane) AdvanceSequence(_ context.Context, _ control.Identity, reference execution.RuntimeSequenceReference) (string, error) {
	p.calls++
	p.reference = reference
	return "progress", nil
}
func TestRuntimeProgressDefaultsOnlyOmittedMembers(t *testing.T) {
	for _, field := range []string{"", "schema_version", "activity_budget_ms", "poll_interval_ms"} {
		t.Run(field, func(t *testing.T) {
			assertProgressMember(t, field)
		})
	}
}

func assertProgressMember(t *testing.T, field string) {
	t.Helper()
	plane := &progressRecordingPlane{}
	fields := map[string]any{"engine_id": "sha256:" + strings.Repeat("a", 64), "kind": "run", "execution_id": "run", "scope_id": "scope", "request_digest": "sha256:" + strings.Repeat("b", 64), "worker_id": "worker", "state_queue": "queue"}
	if field != "" {
		fields[field] = nil
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	_, _, status, err := runtimeProgress(routeContext{plane: plane}, httptest.NewRequestWithContext(t.Context(), "POST", "/runtime/progress", nil), raw)
	if field != "" {
		if err != nil || status != 422 || plane.calls != 0 {
			t.Fatalf("explicit null: status=%d calls=%d error=%v", status, plane.calls, err)
		}
		return
	}
	if err != nil || status != 200 || plane.calls != 1 || plane.reference.SchemaVersion != "raes-runtime-sequence/v1" || plane.reference.ActivityBudget != time.Minute || plane.reference.PollInterval != time.Second {
		t.Fatalf("defaults: status=%d calls=%d reference=%+v error=%v", status, plane.calls, plane.reference, err)
	}
}
