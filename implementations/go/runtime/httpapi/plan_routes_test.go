package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
)

func TestPhaseRequestDocumentChecksTheSelectedPlanSchema(t *testing.T) {
	for _, phase := range []control.PlanPhase{control.Provisioning, control.Orchestration, control.Evaluation} {
		t.Run(string(phase), func(t *testing.T) {
			raw := minimalPlanFixture(t, phase)
			normalized, status, err := phaseRequestDocument(raw, phase)
			if err != nil || status != http.StatusOK {
				t.Fatalf("valid %s plan: status=%d body=%s error=%v", phase, status, normalized, err)
			}
			var document any
			if decodeErr := json.Unmarshal(normalized, &document); decodeErr != nil || !sameJSON(raw, document) {
				t.Fatalf("normalization changed the %s plan: %s, %v", phase, normalized, decodeErr)
			}
			if _, status, err := phaseRequestDocument([]byte(`{"operations":false}`), phase); err != nil || status != http.StatusUnprocessableEntity {
				t.Fatalf("invalid %s plan: status=%d error=%v", phase, status, err)
			}
		})
	}
}

func minimalPlanFixture(t *testing.T, phase control.PlanPhase) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../../../.tools/fixtures/contracts/fixtures/plans/" + string(phase) + "-plan-v1/valid/minimal.json") // #nosec G304 -- Tests supply a fixed plan phase.
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type refusingPlanAuthority struct{ calls atomic.Int32 }

func (a *refusingPlanAuthority) Authorize(context.Context, control.Identity, string, string) error {
	a.calls.Add(1)
	return fault.New(fault.Authorization, "plan-not-authorized", nil)
}

func TestPlanRouteDoesNotMislabelSubmissionRefusalsAsTeardownMismatches(t *testing.T) {
	authority := &refusingPlanAuthority{}
	handler := admissionTestHandlerWithAuthority(t, authority)
	raw := minimalPlanFixture(t, control.Provisioning)
	principal := Principal{Identity: "operator", TargetName: "stub", Roles: []Role{Operator}}
	identity := requestIdentity{principal: principal, scopes: principalScopes(principal)}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/operations/provisioning", nil)
	body, _, status, routeErr := planRoute(control.Provisioning)(routeContext{plane: handler.state.plane, identity: identity}, request, raw)
	if routeErr != nil || status != http.StatusForbidden || authority.calls.Load() != 1 {
		t.Fatalf("submission refusal: status=%d calls=%d error=%v", status, authority.calls.Load(), routeErr)
	}
	if _, mismatch := body.(routeRefusal); mismatch {
		t.Fatal("a generic authorization refusal was reported as a teardown envelope mismatch")
	}
}
