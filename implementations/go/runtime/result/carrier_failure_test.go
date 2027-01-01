package result

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func corruptResultField(t *testing.T, field *binding.Field[json.RawMessage]) {
	t.Helper()
	if err := field.UnmarshalJSON([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	raw, _ := field.Value()
	raw[0] = '!'
}
func responseFailureFixture(t *testing.T) (Context, binding.BackendOperationResponseV1) {
	t.Helper()
	validator, err := admission.New()
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Validator: validator, TargetScope: "target-1", RunScope: "run-1"}
	if err = c.Operation.OperationId.UnmarshalJSON([]byte(`"operation-1"`)); err != nil {
		t.Fatal(err)
	}
	load := func(name string, target any) {
		t.Helper()
		raw, err := os.ReadFile("../../../../.tools/fixtures/contracts/fixtures/control-plane/" + name) //nolint:gosec // Names are selected only from the fixed fixture paths below.
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, target); err != nil {
			t.Fatal(err)
		}
	}
	load("backend-operation-capabilities-v1/valid/provider.json", &c.InstalledCapabilities)
	load("backend-operation-request-v1/valid/cancel-race.json", &c.Request)
	var command binding.BackendOperationControlV1
	load("backend-operation-control-v1/valid/cancel-race-01.json", &command)
	c.ControlRequest = &command
	var response binding.BackendOperationResponseV1
	load("backend-operation-response-v1/valid/cancel-race-02.json", &response)
	return c, response
}
func TestResultAdmissionRefusesUnreadableRequestControlAndResponse(t *testing.T) {
	for _, field := range []string{"request", "control", "response"} {
		t.Run(field, func(t *testing.T) {
			c, response := responseFailureFixture(t)
			switch field {
			case "request":
				corruptResultField(t, &c.Request.WorkflowStep)
			case "control":
				if err := c.ControlRequest.Binding.UnmarshalJSON([]byte(`{"context":{"parent_operation_id":{}}}`)); err != nil {
					t.Fatal(err)
				}
				bound, _ := c.ControlRequest.Binding.Value()
				scope, _ := bound.Context.Value()
				parent, _ := scope.ParentOperationId.Value()
				parent[0] = '!'
			case "response":
				corruptResultField(t, &response.Message)
			}
			if _, err := AdmitResult(c, response); err == nil {
				t.Fatal("unreadable carrier supplied a result")
			}
		})
	}
	c, _ := responseFailureFixture(t)
	var request binding.WorkflowStepDispatchV1
	corruptResultField(t, &request.ExecutionPolicy)
	if _, err := AdmitStepResult(t.Context(), c, request, binding.WorkflowStepResponseV1{}); err == nil {
		t.Fatal("unreadable workflow dispatch supplied a step result")
	}
	for _, detail := range []map[string]any{{"invalid": json.RawMessage(`{`)}, {"invalid": json.RawMessage(`1e9999`)}} {
		if _, err := copyDetails(detail); err == nil {
			t.Fatal("unreadable or unbounded details escaped detachment")
		}
	}
}
