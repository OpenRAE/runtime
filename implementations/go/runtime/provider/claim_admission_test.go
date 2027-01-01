package provider_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/digest"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestNewClaimRequiresResolutionForAnIndeterminatePredecessor(t *testing.T) {
	const now = "2026-01-01T00:00:00Z"
	parent := recordAtLifecycle(t, "indeterminate", now)
	parentID, _ := parent.Receipt().OperationId.Value()
	data := recordInput(t)
	setClaimFixtureScope(t, &data, "new-operation", "provisioning", nil, commitment)
	candidate := makeRecord(t, data)
	resolution := resolutionClaimFixture(t, parentID)
	for _, row := range []struct {
		name        string
		resolutions []provider.OperationRecord
		want        error
	}{
		{"unresolved", nil, provider.ErrIndeterminateBlocked},
		{"foreign target", []provider.OperationRecord{resolutionClaimFixture(t, "another-operation")}, provider.ErrIndeterminateBlocked},
		{"verified resolution", []provider.OperationRecord{resolution}, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			records := append([]provider.OperationRecord{parent}, row.resolutions...)
			if err := provider.ValidateNewClaim(candidate, provider.ClaimState{Records: records}, provider.ClaimOptions{}); !errors.Is(err, row.want) {
				t.Fatalf("admission returned %v, expected %v", err, row.want)
			}
		})
	}
	if err := provider.ValidateNewClaim(candidate, provider.ClaimState{Records: []provider.OperationRecord{candidate}}, provider.ClaimOptions{}); !errors.Is(err, provider.ErrConflict) {
		t.Fatalf("duplicate operation identity passed first-claim admission: %v", err)
	}
}

func TestRefusedTeardownNamesTheMismatchOnlyToItsAuthority(t *testing.T) {
	const mismatch = "conflict: runtime-teardown-realization-envelope-mismatch"
	data := provider.OperationData(recordAtLifecycle(t, "indeterminate", "2026-01-01T00:00:00Z"))
	diagnostics, err := json.Marshal([]map[string]string{
		{"code": "runtime.control-plane.teardown-realization-envelope-mismatch", "severity": "error", "address": "/runtime.control-plane", "domain": "runtime", "message": "Mismatch."},
		{"code": "runtime.control-plane.operation-indeterminate", "severity": "error", "address": "/state", "domain": "runtime",
			"message": "Operation outcome could not be established; explicit resolution is required."},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = data.Status.Diagnostics.UnmarshalJSON(diagnostics); err != nil {
		t.Fatal(err)
	}
	setClaimFixtureScope(t, &data, "refused-teardown", "provisioning", nil, commitment)
	refused := makeRecord(t, data)
	setClaimFixtureScope(t, &data, "refused-evaluation", "evaluation", nil, commitment)
	foreign := makeRecord(t, data)
	input := recordInput(t)
	setClaimFixtureScope(t, &input, "new-operation", "provisioning", nil, commitment)
	candidate := makeRecord(t, input)
	for _, row := range []struct {
		name   string
		record provider.OperationRecord
		want   string
	}{
		{"same authority", refused, mismatch},
		{"other authority", foreign, provider.ErrIndeterminateBlocked.Error()},
		{"other cause", recordAtLifecycle(t, "indeterminate", "2026-01-01T00:00:00Z"), provider.ErrIndeterminateBlocked.Error()},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := provider.ValidateNewClaim(candidate, provider.ClaimState{Records: []provider.OperationRecord{row.record}}, provider.ClaimOptions{})
			if !errors.Is(err, provider.ErrIndeterminateBlocked) || err.Error() != row.want {
				t.Fatalf("admission returned %v, want %s", err, row.want)
			}
		})
	}
}

func TestWorkflowCancellationCannotBypassAnOrdinaryInvocationReservation(t *testing.T) {
	prior := makeRecord(t, providerTranscriptFixture(t, "accepted", []string{"accepted-01", "accepted-02"}, ""))
	data := recordInput(t)
	setClaimFixtureScope(t, &data, "workflow-cancellation", "workflow-cancellation", nil, commitment)
	candidate := makeRecord(t, data)
	state := provider.ClaimState{Records: []provider.OperationRecord{prior}}
	if err := provider.ValidateNewClaim(candidate, state, provider.ClaimOptions{}); !errors.Is(err, provider.ErrConflict) {
		t.Fatalf("workflow cancellation bypassed a nonworkflow reservation: %v", err)
	}
}

func TestNewClaimRefusesUnavailableOrInconsistentLedgerState(t *testing.T) {
	active := makeRecord(t, recordInput(t))
	terminal := recordAtLifecycle(t, "succeeded", "2026-01-01T00:00:00Z")
	for _, row := range []struct {
		name      string
		candidate provider.OperationRecord
		state     provider.ClaimState
		block     provider.NewClaimBlock
		want      error
	}{
		{"missing candidate", nil, provider.ClaimState{}, provider.ClaimAllowed, provider.ErrConflict},
		{"negative revision", active, provider.ClaimState{Snapshot: provider.SnapshotState{Revision: -1}}, provider.ClaimAllowed, provider.ErrConflict},
		{"terminal candidate", terminal, provider.ClaimState{}, provider.ClaimAllowed, provider.ErrConflict},
		{"missing retained record", active, provider.ClaimState{Records: []provider.OperationRecord{nil}}, provider.ClaimAllowed, provider.ErrConflict},
		{"stale snapshot", active, provider.ClaimState{}, provider.BlockStaleBaseSnapshot, provider.ErrStaleBaseSnapshot},
		{"indeterminate state", active, provider.ClaimState{}, provider.BlockIndeterminate, provider.ErrIndeterminateBlocked},
		{"explicit stop", active, provider.ClaimState{EffectAdmissionStopped: true}, provider.ClaimAllowed, provider.ErrAdmissionStopped},
		{"unknown block", active, provider.ClaimState{}, "unknown", provider.ErrConflict},
	} {
		t.Run(row.name, func(t *testing.T) {
			if err := provider.ValidateNewClaim(row.candidate, row.state, provider.ClaimOptions{NewClaimBlocked: row.block}); !errors.Is(err, row.want) {
				t.Fatalf("admission returned %v, want %v", err, row.want)
			}
		})
	}
}

//nolint:ireturn // The fixture uses the provider-owned sealed record.
func resolutionClaimFixture(t *testing.T, parent string) provider.OperationRecord {
	t.Helper()
	const now = "2026-01-01T00:00:00Z"
	data := provider.OperationData(recordAtLifecycle(t, "succeeded", now))
	data.IdempotencyKey = "resolution-once"
	commitment := digest.SHA256([]byte(`{"base_snapshot":null,"domain":"raes.runtime.control-plane.indeterminate-resolution.request-commitment/v1","request":{"disposition":"accept-current-snapshot"}}`))
	setClaimFixtureScope(t, &data, "resolution-operation", "indeterminate-resolution", &parent, commitment)
	return makeRecord(t, data)
}

func setClaimFixtureScope(t *testing.T, data *provider.OperationRecordData, id, kind string, parent *string, digest string) {
	t.Helper()
	context, err := json.Marshal(map[string]any{
		"actor_id": "operator", "authorization_scope": []string{"role:operator"}, "operation_kind": kind,
		"parent_operation_id": parent, "request_commitment": digest, "run_scope": "run:default", "target_scope": "target:stub",
	})
	if err != nil {
		t.Fatal(err)
	}
	operation, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []struct {
		raw    []byte
		decode func([]byte) error
	}{
		{context, data.Receipt.Context.UnmarshalJSON}, {context, data.Status.Context.UnmarshalJSON},
		{operation, data.Receipt.OperationId.UnmarshalJSON}, {operation, data.Status.OperationId.UnmarshalJSON},
	} {
		if err := field.decode(field.raw); err != nil {
			t.Fatal(err)
		}
	}
}

// Python: participant_driver_failure.commit_driver_failure writes the record
// with save_record, past every claim-time block. Only that record is exempt.
func TestClockDriverFailureRecordIsAdmittedAfterAdmissionStops(t *testing.T) {
	failure := digest.SHA256([]byte(`{"base_snapshot":null,"domain":"raes.runtime.control-plane.composition-phase.request-commitment/v1","request":{"clock_driver_failure":["runtime.participant-clock-driver-failed"]}}`))
	record := func(edit func(*provider.OperationRecordData)) provider.OperationRecord {
		data := recordInput(t)
		data.IdempotencyKey = ""
		setClaimFixtureScope(t, &data, "driver-failure", "composition-phase", nil, failure)
		_ = data.Receipt.Domain.UnmarshalJSON([]byte(`"participant"`))
		_ = data.Status.Domain.UnmarshalJSON([]byte(`"participant"`))
		_ = data.Status.State.UnmarshalJSON([]byte(`"running"`))
		if edit != nil {
			edit(&data)
		}
		return makeRecord(t, data)
	}
	blocked := recordAtLifecycle(t, "indeterminate", "2026-01-01T00:00:00Z")
	state := provider.ClaimState{Records: []provider.OperationRecord{blocked}, EffectAdmissionStopped: true}
	if err := provider.ValidateNewClaim(record(nil), state, provider.ClaimOptions{}); err != nil {
		t.Fatalf("driver failure record was refused: %v", err)
	}
	parent := "parent-operation"
	for name, edit := range map[string]func(*provider.OperationRecordData){
		"other request": func(data *provider.OperationRecordData) {
			setClaimFixtureScope(t, data, "driver-failure", "composition-phase", nil, commitment)
		},
		"other kind": func(data *provider.OperationRecordData) {
			setClaimFixtureScope(t, data, "driver-failure", "provisioning", nil, failure)
		},
		"child": func(data *provider.OperationRecordData) {
			setClaimFixtureScope(t, data, "driver-failure", "composition-phase", &parent, failure)
		},
		"retry key":     func(data *provider.OperationRecordData) { data.IdempotencyKey = "retry" },
		"history heads": func(data *provider.OperationRecordData) { data.DecisionHistoryHeads = map[string]*string{"h": nil} },
		"other domain": func(data *provider.OperationRecordData) {
			_ = data.Receipt.Domain.UnmarshalJSON([]byte(`"orchestration"`))
			_ = data.Status.Domain.UnmarshalJSON([]byte(`"orchestration"`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := provider.ValidateNewClaim(record(edit), state, provider.ClaimOptions{}); err == nil {
				t.Fatal("a record other than the driver failure passed stopped admission")
			}
		})
	}
	if err := provider.ValidateNewClaim(record(nil), provider.ClaimState{}, provider.ClaimOptions{NewClaimBlocked: provider.BlockCurrentState}); err == nil {
		t.Fatal("a caller-requested block was bypassed")
	}
}
