package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

type admissionTestAuthority struct{}

func (admissionTestAuthority) Authorize(context.Context, control.Identity, string, string) error {
	return nil
}

func admissionTestHandler(t *testing.T) *Handler {
	t.Helper()
	return admissionTestHandlerWithAuthority(t, admissionTestAuthority{})
}

func admissionTestHandlerWithAuthority(t *testing.T, authority control.Authority) *Handler {
	t.Helper()
	manifest, err := stub.Manifest(stub.DefaultOptions())
	if err != nil {
		t.Fatal("backend manifest:", err)
	}
	provisioner, err := stub.NewProvisioner()
	if err != nil {
		t.Fatal("provisioner:", err)
	}
	orchestrator, err := stub.NewOrchestrator()
	if err != nil {
		t.Fatal("orchestrator:", err)
	}
	evaluator, err := stub.NewEvaluator()
	if err != nil {
		t.Fatal("evaluator:", err)
	}
	participant, err := stub.NewParticipantRuntime()
	if err != nil {
		t.Fatal("participant:", err)
	}
	target, err := control.NewTarget(manifest, control.Components{
		Provisioner: provisioner, Orchestrator: orchestrator, Evaluator: evaluator, Participant: participant,
	})
	if err != nil {
		t.Fatal("target:", err)
	}
	supervision := control.DefaultSupervision()
	// Allow cold schema validation under race detection in this authentication fixture.
	supervision.Commit = time.Minute
	supervision.Drain = time.Second
	plane, err := control.New(target, control.Options{
		Store: store.NewMemory(), Clock: func() time.Time {
			return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		}, Authority: authority, Supervision: supervision,
	})
	if err != nil {
		t.Fatal("runtime owner:", err)
	}
	t.Cleanup(func() {
		if closeErr := plane.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	security := DefaultSecurity()
	security.BearerTokens = map[string]Principal{
		"reader": {Identity: "reader", TargetName: "stub", Roles: []Role{Auditor}},
	}
	handler, err := New(plane, Options{Security: &security})
	if err != nil {
		t.Fatal("HTTP handler:", err)
	}
	handler.state.routes = nil
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		handler.state.routes = append(handler.state.routes, route{
			method: method, path: "/probe", lane: readLane,
			run: func(routeContext, *http.Request, []byte) (any, string, int, error) {
				return nil, "", http.StatusNoContent, nil
			},
		})
	}
	t.Cleanup(func() {
		if err := handler.Close(); err != nil {
			t.Error(err)
		}
	})
	return handler
}

func TestAuthenticationAdmissionEnforcesReadRolesAndReleasesCapacity(t *testing.T) {
	handler := admissionTestHandler(t)
	for _, row := range []struct {
		method, token string
		status        int
	}{
		{http.MethodGet, "reader", http.StatusNoContent},
		{http.MethodPost, "reader", http.StatusForbidden},
		{http.MethodGet, "invalid", http.StatusUnauthorized},
	} {
		t.Run(row.method+"/"+row.token, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), row.method, "/probe", nil)
			request.Header.Set("Authorization", "Bearer "+row.token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != row.status {
				t.Fatalf("authentication admission: status=%d body=%s", response.Code, response.Body)
			}
			if len(handler.state.lanes[authLane]) != 0 {
				t.Fatal("authentication admission retained capacity after returning")
			}
		})
	}
}

func TestAuthenticationAdmissionChecksOwnerOnlyAfterCredentials(t *testing.T) {
	handler := admissionTestHandler(t)
	if err := handler.state.plane.Close(); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		token, detail string
		status        int
	}{
		{"reader", unavailableDetail, http.StatusServiceUnavailable},
		{"invalid", "unauthorized", http.StatusUnauthorized},
	} {
		t.Run(row.token, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/probe", nil)
			request.Header.Set("Authorization", "Bearer "+row.token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != row.status || response.Body.String() != `{"detail":"`+row.detail+`"}` {
				t.Fatalf("closed owner admission: status=%d body=%s", response.Code, response.Body)
			}
			if len(handler.state.lanes[authLane]) != 0 {
				t.Fatal("closed owner refusal retained authentication capacity")
			}
		})
	}
}
