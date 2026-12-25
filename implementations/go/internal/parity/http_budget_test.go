package parity

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/httpapi"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

const budgetExecutionScope = "participant.execution-policy.operator"

// stalledStore does not answer a state read before its time budget ends.
type stalledStore struct {
	provider.AtomicStore

	stalled atomic.Bool
}

func (s *stalledStore) LoadRecords(ctx context.Context) (map[string]provider.OperationRecord, error) {
	if s.stalled.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.AtomicStore.LoadRecords(ctx)
}

func (s *stalledStore) LoadSnapshotState(ctx context.Context) (provider.SnapshotState, error) {
	if s.stalled.Load() {
		<-ctx.Done()
		return provider.SnapshotState{}, ctx.Err()
	}
	return s.AtomicStore.LoadSnapshotState(ctx)
}

type stalledAuthority struct {
	participantFixtureAuthority

	stalled atomic.Bool
}

func (a *stalledAuthority) Authorize(ctx context.Context, identity control.Identity, action, target string) error {
	if a.stalled.Load() {
		<-ctx.Done()
		return ctx.Err()
	}
	return a.participantFixtureAuthority.Authorize(ctx, identity, action, target)
}

// stalledLease does not confirm its owner until the test releases it.
type stalledLease struct {
	stalled atomic.Bool
	confirm chan struct{}
}

func (l *stalledLease) AssertOwner() error {
	if l.stalled.Load() {
		<-l.confirm
	}
	return nil
}

func (*stalledLease) Closed() bool { return false }
func (*stalledLease) Close() error { return nil }

func TestHTTPExpiredRuntimeBudgetReturnsTheReferenceDeadlineResponse(t *testing.T) {
	for _, row := range []struct{ name, stalled, method, path, body string }{
		{"plain read", "store", "GET", "/operations/none", ""},
		{"summary", "store", "GET", "/apparatus/operational-summary", ""},
		{"inject read", "store", "GET", "/operations/none/inject-outcome", ""},
		{"supervision", "store", "GET", "/operations/none/controls/c", ""},
		{"execution state", "store", "GET", "/participant-executions/" + budgetExecutionScope, ""},
		{"resolution", "store", "POST", "/operations/none/resolution", `{"disposition":"accept-current-snapshot"}`},
		{"plain read authority", "authority", "GET", "/operations/none", ""},
		{"supervision authority", "authority", "GET", "/operations/none/controls/c", ""},
		{"cancellation authority", "authority", "GET", "/operations/none/participant-cancellation", ""},
		{"execution state authority", "authority", "GET", "/participant-executions/" + budgetExecutionScope, ""},
		{"resolution authority", "authority", "POST", "/operations/none/resolution", `{"disposition":"accept-current-snapshot"}`},
		{"plan authority", "authority", "POST", "/operations/provisioning", `{"operations":[],"realization_authority":[]}`},
		{"plain read lease", "lease", "GET", "/operations/none", ""},
		{"supervision lease", "lease", "GET", "/operations/none/controls/c", ""},
		{"execution state lease", "lease", "GET", "/participant-executions/" + budgetExecutionScope, ""},
		{"resolution lease", "lease", "POST", "/operations/none/resolution", `{"disposition":"accept-current-snapshot"}`},
		{"plan lease", "lease", "POST", "/operations/provisioning", `{"operations":[],"realization_authority":[]}`},
		{"execution state readback", "readback", "GET", "/participant-executions/" + budgetExecutionScope, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkExpiredBudget(t, row.stalled, row.method, row.path, row.body) })
		})
	}
}

type stalledViewEvidence struct{ unavailableViewEvidence }

func (*stalledViewEvidence) ResolveParticipantViewEvidence(ctx context.Context, _ control.ViewEvidenceRequest) (control.CrossingEvidence, error) {
	<-ctx.Done()
	return control.CrossingEvidence{}, ctx.Err()
}

func TestHTTPGovernedReadReportsAnExpiredEvidenceBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture, err := openParticipantFixtureWithCrossing(t.Context(), store.NewMemory(), &stalledViewEvidence{})
		if err != nil {
			t.Fatal(err)
		}
		security := httpapi.DefaultSecurity()
		security.BearerTokens = map[string]httpapi.Principal{"operator": {Identity: "operator", TargetName: "stub", Roles: []httpapi.Role{httpapi.Operator},
			ControlSubjects:  []httpapi.SubjectBinding{{ParticipantAddress: "participants.blue.rl", SubjectRef: "controller"}},
			AudienceSubjects: []httpapi.SubjectBinding{{ParticipantAddress: "participants.blue.rl", SubjectRef: "audience:blue"}}}}
		handler, err := httpapi.New(fixture.plane, httpapi.Options{Security: &security})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := handler.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
		request := httptest.NewRequestWithContext(t.Context(), "POST", "/participants/participants.blue.rl/episodes/initialize", strings.NewReader(`{"episode_id":"budget-http"}`))
		request.Header.Set("Authorization", "Bearer operator")
		response := httptest.NewRecorder()
		if handler.ServeHTTP(response, request); response.Code != 200 {
			t.Fatalf("initialize=%d", response.Code)
		}
		requireDeadlineResponse(t, handler, "GET", "/participants/participants.blue.rl/status", "")
	})
}

func requireDeadlineResponse(t *testing.T, handler *httpapi.Handler, method, path, body string) {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer operator")
	request.Header.Set("Idempotency-Key", "budget")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 503 || response.Body.String() != `{"detail":"control-plane call deadline exceeded"}` {
		t.Fatalf("expired budget: status=%d body=%s", response.Code, response.Body.String())
	}
}

func checkExpiredBudget(t *testing.T, stalled, method, path, body string) {
	t.Helper()
	ledger, authority := &stalledStore{AtomicStore: store.NewMemory()}, &stalledAuthority{}
	lease := &stalledLease{confirm: make(chan struct{})}
	handler := expiredBudgetHandler(t, ledger, authority, lease)
	t.Cleanup(func() {
		lease.stalled.Store(false)
		close(lease.confirm)
	})
	lease.stalled.Store(stalled == "lease")
	ledger.stalled.Store(stalled == "store")
	authority.stalled.Store(stalled == "authority")
	requireDeadlineResponse(t, handler, method, path, body)
	events, err := ledger.ReadAudit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Action == "http-internal-error" {
			t.Fatal("an expired budget was recorded as an internal error")
		}
	}
}

func expiredBudgetHandler(t *testing.T, ledger *stalledStore, authority control.Authority, lease provider.OwnerLease) *httpapi.Handler {
	t.Helper()
	target, state := httpExecutionTarget(t, budgetExecutionScope, true)
	plane, err := control.New(target, control.Options{Store: ledger, Lease: lease, Clock: participantFixtureClock, Authority: authority, EnforceFinalSinkFlowControl: new(false)})
	if err != nil {
		t.Fatal(err)
	}
	saveExecutionState(t, ledger, budgetExecutionScope, state)
	security := httpapi.DefaultSecurity()
	security.BearerTokens = map[string]httpapi.Principal{"operator": {Identity: "operator", TargetName: "stub", Roles: []httpapi.Role{httpapi.Operator}}}
	handler, err := httpapi.New(plane, httpapi.Options{Security: &security})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ledger.stalled.Store(false)
		if closeErr := handler.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return handler
}

func saveExecutionState(t *testing.T, ledger provider.AtomicStore, scope string, state binding.ParticipantExecutionServiceStateV1) {
	t.Helper()
	cut, err := ledger.LoadSnapshotState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	services, err := json.Marshal(map[string]binding.ParticipantExecutionServiceStateV1{scope: state})
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(services, &cut.Snapshot.ParticipantExecutionServices); err != nil {
		t.Fatal(err)
	}
	if _, err = ledger.SaveSnapshot(t.Context(), cut.Snapshot, cut.Revision); err != nil {
		t.Fatal(err)
	}
}
