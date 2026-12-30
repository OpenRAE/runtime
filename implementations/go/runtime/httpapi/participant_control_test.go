package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
)

type participantControlFailurePlane struct {
	control.ControlPlane

	failure          error
	calls            int
	participant, key string
}

func (p *participantControlFailurePlane) RecordParticipantControl(_ context.Context, _ control.Identity, participant string,
	_ admission.Fragment, _ *control.CrossingEvidence, key string) (binding.OperationReceiptV1, error) {
	p.calls++
	p.participant, p.key = participant, key
	return binding.OperationReceiptV1{}, p.failure
}

func TestParticipantControlKeepsAuthorizationAndDeadlineRefusalsDistinct(t *testing.T) {
	deadline := fault.New(fault.Authorization, "control-deadline", context.DeadlineExceeded)
	for _, row := range []struct {
		name          string
		failure, want error
		status        int
		forbidden     bool
	}{
		{"authorization", fault.New(fault.Authorization, "control-denied", nil), nil, http.StatusForbidden, true},
		{"deadline", deadline, deadline, 0, false},
		{"conflict", fault.New(fault.Conflict, "control-conflict", nil), nil, http.StatusConflict, false},
		{"success", nil, nil, http.StatusOK, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			plane := &participantControlFailurePlane{failure: row.failure}
			identity := requestIdentity{principal: Principal{Identity: "controller", TargetName: "stub", Roles: []Role{Operator}}}
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/participants/p/control-occurrences", nil)
			request.SetPathValue("participant_address", "participants.p")
			request.Header.Set(idempotencyKeyHeader, "control-request")
			const raw = `{"kind":"handoff","declaration_ref":"control.transition","episode_id":"episode","client_correlation_id":"control-request","policy_revision":"1","expected_state_revision":0,"provenance_refs":["provenance:test"],"evidence_refs":["evidence:test"],"object_marking_refs":["marking:test"],"limitation_refs":["limitation:test"],"completion_evidence_ref":"evidence:complete"}`
			body, _, status, err := participantControl(routeContext{plane: plane, identity: identity}, request, []byte(raw))
			if status != row.status || !errors.Is(err, row.want) || plane.calls != 1 || plane.participant != "participants.p" || plane.key != "control-request" {
				t.Fatalf("control response: status=%d calls=%d participant=%q key=%q error=%v", status, plane.calls, plane.participant, plane.key, err)
			}
			refusal, forbidden := body.(routeRefusal)
			if forbidden != row.forbidden {
				t.Fatalf("authorization refusal=%t, want %t", forbidden, row.forbidden)
			}
			if forbidden && (refusal.detail != forbiddenDetail || refusal.audit.Identity != "controller" || refusal.audit.Reason != "forbidden-subject") {
				t.Fatalf("authorization refusal lost its public detail or audit identity: %+v", refusal)
			}
		})
	}
}
