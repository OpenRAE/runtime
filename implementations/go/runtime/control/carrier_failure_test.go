package control

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestPhaseCarriersRefuseWrongCollectionTypes(t *testing.T) {
	for _, phase := range []PlanPhase{Provisioning, Orchestration, Evaluation} {
		t.Run(string(phase), func(t *testing.T) {
			for _, value := range []any{true, json.Number("3"), map[string]any{"unexpected": true}} {
				if result, err := phaseCarrier(phase, map[string]any{"operations": value}); err == nil || result != nil {
					t.Fatalf("non-list operations acquired a phase carrier: %v", err)
				}
			}
			if result, err := phaseCarrier(phase, map[string]any{"operations": []any{json.RawMessage(`{`)}}); err == nil || result != nil {
				t.Fatalf("unserializable operations acquired a phase carrier: %v", err)
			}
		})
	}
	if result, err := phaseCarrier("unknown", map[string]any{}); err == nil || result != nil {
		t.Fatalf("an unknown phase acquired a carrier: %v", err)
	}
}

func TestControlRealizationRefusesUnserializableInputsBeforeOwnerCalls(t *testing.T) {
	owner := new(runtimeOwner)
	broken := json.RawMessage(`{`)
	for name, call := range map[string]func() error{
		"realization row": func() error {
			return owner.admitControlV1Realization(t.Context(), controlEvaluation{}, nil,
				map[string]json.RawMessage{"invalid": broken}, nil)
		},
		"realization value": func() error {
			return owner.admitControlV1Realization(t.Context(), controlEvaluation{}, nil,
				map[string]json.RawMessage{}, broken)
		},
		"realization identity": func() error {
			_, _, err := controlV1RealizationRow(controlEvaluation{}, broken)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("an unreadable realization reached owner-dependent validation")
			}
		})
	}
}

func TestControlRealizationRequiresAChildClaim(t *testing.T) {
	fixture := pendingStore(t, stateRunning)
	claim := fixture.records[interruptedID]
	if claim == nil || claim.AdmissionContext().ParentOperationID != nil {
		t.Fatal("fixture did not supply an independent operation")
	}
	witness, err := controlV1RealizationAuthority(nil, claim, json.RawMessage(`{}`))
	if !errors.Is(err, provider.ErrConflict) || witness != nil {
		t.Fatalf("an independent operation supplied child realization authority: %v", err)
	}
}

func TestCrossingRowsPreserveTheirPredecessorOnEncodingFailure(t *testing.T) {
	before := []json.RawMessage{json.RawMessage(`{"event_id":"committed"}`)}
	for _, rows := range [][]any{{json.RawMessage(`{`)}, {make(chan int)}} {
		result, err := appendCrossingRows(before, rows)
		if err == nil || result != nil || len(before) != 1 || string(before[0]) != `{"event_id":"committed"}` {
			t.Fatalf("unserializable crossing changed retained evidence: %v", err)
		}
	}
}

func TestOwnerInputEncodersRefuseUnreadableCarriersBeforeUsingPorts(t *testing.T) {
	owner := new(runtimeOwner)
	broken := json.RawMessage(`{`)
	for name, encode := range map[string]func() error{
		"materialization phase": func() error {
			_, err := owner.planMaterialization(Provisioning, broken)
			return err
		},
		"materialization document": func() error {
			_, err := owner.admitMaterializationDocument("unused", broken)
			return err
		},
		"materialization predecessor": func() error {
			_, err := materializationPredecessor(unreadableSnapshot(t))
			return err
		},
		"execution budget": func() error {
			_, err := owner.planExecutionBudget(broken)
			return err
		},
		"observation plan": func() error {
			_, err := owner.planObservationCut(t.Context(), Provisioning, broken, false)
			return err
		},
		"projection row": func() error {
			_, err := scopedProjectionRow(broken)
			return err
		},
		"projection history": func() error {
			_, err := projectedHistory([]json.RawMessage{broken}, "episode")
			return err
		},
		"scheduling predecessor": func() error {
			_, err := sameSchedulingIdentity(broken, map[string]any{})
			return err
		},
		"scheduling proposal": func() error {
			_, err := sameSchedulingIdentity(map[string]any{}, broken)
			return err
		},
		"workflow timeout": func() error {
			_, _, err := expiredWorkflow(binding.RuntimeSnapshotV1{}, "workflow", broken, time.Time{})
			return err
		},
		"mixed stage rows": func() error {
			_, err := encodedRows([]json.RawMessage{broken})
			return err
		},
		"resource reservation": func() error {
			_, _, err := operationReservations(map[string]json.RawMessage{"event": broken}, "operation")
			return err
		},
		"reserved quantity": func() error {
			_, err := reservedQuantity(broken)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := encode(); err == nil {
				t.Fatal("an unreadable carrier reached owner-dependent processing")
			}
		})
	}
}

func corruptRawField(t *testing.T, field *binding.Field[json.RawMessage]) {
	t.Helper()
	if err := field.UnmarshalJSON([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	value, _ := field.Value()
	value[0] = '!'
}

func TestTypedCarrierEncodersRefuseCorruptedRetainedPayloads(t *testing.T) {
	var request binding.BackendOperationRequestV1
	corruptRawField(t, &request.WorkflowStep)
	if _, err := supervisionRequestDigest(request); err == nil {
		t.Fatal("an unreadable workflow payload acquired a request digest")
	}
	if _, err := makeCorrelationContext(provider.OperationRecordData{Invocation: &provider.InvocationState{Request: request}}); err == nil {
		t.Fatal("an unreadable request acquired an inject correlation context")
	}
	var step binding.WorkflowStepResponseV1
	corruptRawField(t, &step.AttemptProvenance)
	if _, err := providerStepResultDigest(step); err == nil {
		t.Fatal("an unreadable step result acquired a result digest")
	}
	var state binding.TimeRuntimeStateV1
	if err := setField(&state.Clocks, map[string]json.RawMessage{"clock": json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	clocks, _ := state.Clocks.Value()
	clocks["clock"] = json.RawMessage(`{`)
	if _, err := new(runtimeOwner).timeStateValue(&state); err == nil {
		t.Fatal("an unreadable clock acquired an admitted time state")
	}
	var occurrence binding.InjectOccurrenceV1
	if err := setField(&occurrence.Request, map[string]any{"input_ref": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	trigger, _ := occurrence.Request.Value()
	input, _ := trigger.InputRef.Value()
	input[0] = '!'
	if _, err := makeCorrelationContext(provider.OperationRecordData{Inject: &occurrence, Invocation: &provider.InvocationState{}}); err == nil {
		t.Fatal("an unreadable occurrence acquired an inject correlation context")
	}
	if _, err := normalizedInjectOccurrence(occurrence); err == nil {
		t.Fatal("an unreadable occurrence acquired a normalized request")
	}
}

func TestControlContinuationRefusesUnreadablePlanAndPredecessor(t *testing.T) {
	broken := json.RawMessage(`{`)
	for _, input := range []struct {
		source controlEvaluation
		plan   map[string]any
	}{
		{source: controlEvaluation{row: map[string]json.RawMessage{}}, plan: map[string]any{"invalid": broken}},
		{source: controlEvaluation{row: map[string]json.RawMessage{"invalid": broken}}, plan: map[string]any{}},
	} {
		if plan, err := controlContinuationComposition(input.source, input.plan); err == nil || plan != nil {
			t.Fatalf("unreadable continuation acquired a composition: %v", err)
		}
	}
}
