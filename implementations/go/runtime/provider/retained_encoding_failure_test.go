package provider

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func TestProviderRetainedEncodingRequiresReadableEvidence(t *testing.T) {
	broken := json.RawMessage(`{`)
	owner, initErr := recordValidator()
	if initErr != nil {
		t.Fatal(initErr)
	}
	for name, call := range map[string]func() error{
		"orphan retained observation": func() error { _, err := encodeObservation(nil, []RetainedObservation{{}}); return err },
		"malformed disclosure":        func() error { _, err := decodeObservationDisclosures([]storedFragment{{Document: broken}}); return err },
		"unadmitted disclosure": func() error {
			_, err := decodeObservationDisclosures([]storedFragment{{Profile: admission.FragmentProfile("unknown"), Document: json.RawMessage(`{}`)}})
			return err
		},
		"record projection":          func() error { return localCarrier(owner, "operation-status-v1", broken) },
		"canonical invalid bytes":    func() error { _, err := canonical(broken); return err },
		"canonical unbounded number": func() error { _, err := canonical(json.RawMessage(`1e9999`)); return err },
		"history row":                func() error { _, err := historyEntryID(broken); return err },
		"history non-finite value":   func() error { _, err := historyEntryID(json.RawMessage(`{"value":1e9999}`)); return err },
		"empty operation transition": func() error { return ValidateOperationTransition(nil, nil) },
		"unknown run decision":       func() error { _, err := decodeRunDecision("unknown", nil); return err },
		"retained inject record":     func() error { _, err := appendRetainedInject(nil, nil); return err },
		"retained inject commitment": func() error { return validateInjectClaim(&binding.InjectOccurrenceV1{}, nil) },
		"postgres identity": func() error {
			_, err := RuntimeStoreDigest(LedgerIdentity{Kind: "postgresql-ledger", Coordinates: []any{"host", -1, "database", "schema"}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("malformed retained encoding acquired native authority")
			}
		})
	}
	if _, err := decodeObservation(&observationWire{Disclosures: []storedFragment{{Document: broken}}}); err == nil {
		t.Fatal("malformed disclosure escaped observation decoding")
	}
	if _, err := encodeObservation(&ObservationResult{Disclosures: []admission.Fragment{nil}}, nil); err == nil {
		t.Fatal("missing fragment supplied observation evidence")
	}
}

func TestProviderRetainedClaimsRequireBoundedNativeAuthority(t *testing.T) {
	heads := map[string]*string{}
	for n := range 16385 {
		heads[string(rune(n))] = nil
	}
	if validHeads(heads) {
		t.Fatal("oversized history-head map was admitted")
	}

	if toolActionPayload(json.RawMessage(`{"contract_id":"participant-invocation-tool-action/v1","payload":true}`)) != nil {
		t.Fatal("non-object tool payload acquired a claim")
	}
	if _, _, valid := toolActionIdentity(nil); valid {
		t.Fatal("missing claim fields acquired a tool identity")
	}
	if validToolTargets([]any{true}) {
		t.Fatal("non-string target acquired tool authority")
	}
	if _, valid := toolSettlementState("unknown"); valid {
		t.Fatal("unknown settlement acquired terminal state")
	}
	if resolutionChild(nil, nil) || !hasMixedHistory(map[string]*string{"mixed_composition_history:run": nil}) {
		t.Fatal("mixed history or resolution ownership was misclassified")
	}
	if _, err := NewOperationRecord(OperationRecordData{Invocation: &InvocationState{Responses: make([]binding.BackendOperationResponseV1, 1025)}}); err == nil {
		t.Fatal("oversized response history was retained")
	}
	if !errors.Is(validateSupervisionTransition(OperationRecordData{}, OperationRecordData{}, AuditEvent{}), ErrConflict) {
		t.Fatal("unbound supervision transition acquired authority")
	}
}

func TestProviderParticipantResultsRequireAdmittedContractsAndDisposition(t *testing.T) {
	owner, initErr := recordValidator()
	if initErr != nil {
		t.Fatal(initErr)
	}
	for _, raw := range []string{`{`, `{"contract_id":"unknown","payload":{}}`, `{"contract_id":"mixed-control-episode-admission-v1","payload":{}}`} {
		if validParticipantResult(owner, operationWire{ParticipantResult: json.RawMessage(raw)}, OperationAdmissionContext{}) {
			t.Fatal("malformed participant result acquired a contract")
		}
	}
	for _, raw := range []string{`true`, `{"disposition":"failed"}`} {
		if validControlEffectRealization(owner, json.RawMessage(raw), stateSucceeded) {
			t.Fatal("failed realization established an applied effect")
		}
	}
	if validSchedulingLink(operationWire{}, OperationAdmissionContext{}, schedulingPassV1, json.RawMessage(`{}`)) {
		t.Fatal("unbound scheduling result supplied a link")
	}
	if validInjectRecordBounds(operationWire{InjectEvidence: &RetainedInjectEvidence{}}) {
		t.Fatal("missing outcome supplied inject evidence bounds")
	}
}

func TestProviderInjectAndHistoryEncodingRejectsMutableRawCorruption(t *testing.T) {
	owner, initErr := recordValidator()
	if initErr != nil {
		t.Fatal(initErr)
	}
	record := orderedInjectRecord(t, orderClaim{id: "1", head: injectOrderGenesis, predecessor: injectOrderGenesis, position: 1})
	if err := record.data.Inject.Request.UnmarshalJSON([]byte(`{"input_ref":{}}`)); err != nil {
		t.Fatal(err)
	}
	request, _ := record.data.Inject.Request.Value()
	input, _ := request.InputRef.Value()
	input[0] = '!'
	if err := validateInjectRecord(owner, operationWire{Inject: record.data.Inject}); err == nil {
		t.Fatal("corrupted occurrence supplied an inject record")
	}
	if err := validateInjectClaim(record.data.Inject, nil); !errors.Is(err, ErrConflict) {
		t.Fatal("corrupted occurrence acquired an inject claim", err)
	}
	if _, err := injectOrderHead(record.data.Inject); err == nil {
		t.Fatal("corrupted request acquired an inject order head")
	}
	if err := validateInjectOrder(record.data.Inject, [][]byte{[]byte(`true`)}); !errors.Is(err, ErrConflict) {
		t.Fatal("wrongly shaped retained occurrence acquired order authority", err)
	}
	var streams binding.Field[map[string][]json.RawMessage]
	if err := streams.UnmarshalJSON([]byte(`{"stream":[{}]}`)); err != nil {
		t.Fatal(err)
	}
	histories, _ := streams.Value()
	histories["stream"][0] = json.RawMessage(`{`)
	if _, err := historyTail(streams, "stream"); err == nil {
		t.Fatal("corrupted history supplied a head")
	}
	if _, err := HistoryHead(binding.RuntimeSnapshotV1{}, "information_state_history", "stream"); err != nil {
		t.Fatal("empty supported history did not retain an absent head", err)
	}
	metadata := ObservationMetadata{SelectorKey: "selector"}
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`{`)} {
		wire := &observationWire{Retained: []ObservationMetadata{metadata}, Values: []RetainedObservation{{Metadata: metadata, Values: []json.RawMessage{raw}}}}
		if validRetention(wire) {
			t.Fatal("empty or unreadable protected value was retained")
		}
	}
	inputData := operationWire{Version: recordVersion, IdempotencyKey: "key", RequestFingerprint: firstOrderHead, Invocation: &InvocationState{Responses: make([]binding.BackendOperationResponseV1, 1025)}}
	if err := validateRecordBounds(inputData); err == nil {
		t.Fatal("unbounded invocation response count was retained")
	}
	inputData.Invocation = nil
	inputData.InjectEvidence = &RetainedInjectEvidence{}
	if err := validateRecordBounds(inputData); err == nil {
		t.Fatal("incomplete inject evidence was retained")
	}
}
