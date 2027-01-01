package control

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestContinuationProofsRefuseUnreadableParentsOutcomesAndSources(t *testing.T) {
	broken := json.RawMessage(`{`)
	bad := map[string]any{"invalid": broken}
	for name, call := range map[string]func() error{
		"parent admission": func() error {
			_, err := continuationProofRefs(controlContinuationEvidence{}, controlEffectCommitReceipt{}, bad, nil)
			return err
		},
		"parent application": func() error {
			_, err := continuationProofRefs(controlContinuationEvidence{}, controlEffectCommitReceipt{}, nil, bad)
			return err
		},
		"effect fingerprint": func() error {
			_, err := continuationEffectDigests([]map[string]any{{keyEffectID: "effect", "invalid": broken}}, []string{"effect"})
			return err
		},
		"source evaluation": func() error {
			_, err := completeContinuationProof(controlEvaluation{row: map[string]json.RawMessage{"invalid": broken}}, provider.SnapshotState{}, controlContinuationPlan{})
			return err
		},
		"outcome reference": func() error {
			proof := controlContinuationEvidence{outcomes: map[string][]byte{"effect": []byte(`{`)}}
			return proof.addOutcomeReferences()
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("unreadable evidence acquired a continuation proof")
			}
		})
	}
	if controlContinuationHasOrigin(controlEvaluation{}, controlEvaluation{}) {
		t.Fatal("missing source acquired continuation authority")
	}
}

func TestMixedInvocationRefusesUnusableBindingsAndExpiredBudgets(t *testing.T) {
	var binding binding.MixedBackendExecutionBindingV1
	corruptRawField(t, &binding.Subject)
	if _, err := mixedReference(&mixedRuntimeBackend{binding: binding}); err == nil {
		t.Fatal("unreadable binding acquired a command reference")
	}
	if _, err := mixedReference(new(mixedRuntimeBackend)); err == nil {
		t.Fatal("incomplete binding acquired a command reference")
	}
	for _, uncertain := range []bool{false, true} {
		invocation := &mixedInvocation{remaining: func() time.Duration { return time.Microsecond }}
		_, err := mixedCall(t.Context(), nil, invocation, execution.Effect, 0, uncertain, func(context.Context) (bool, error) {
			t.Fatal("expired invocation dispatched a foreign call")
			return false, nil
		})
		if !errors.Is(err, context.DeadlineExceeded) || invocation.uncertain != uncertain {
			t.Fatal("expired invocation lost its uncertainty policy", err)
		}
	}
}

type emptyToolLedger struct{ schedulingLedger }

func (emptyToolLedger) dispatches() []provider.OperationRecord { return nil }

func TestToolEvidenceRequiresAValidBindingAndBoundedParent(t *testing.T) {
	input := invocationToolBinding{Evidence: []json.RawMessage{json.RawMessage(`{`), json.RawMessage(`["foreign",["evidence"]]`)}}
	if input.evidenceFor("boundary") != nil {
		t.Fatal("unreadable or foreign evidence pair supplied boundary evidence")
	}
	port := new(toolPort)
	if port.observationPoint() != "invocation:" {
		t.Fatal("outer invocation fallback lost its observation identity")
	}
	port.policy.Execution = []executionBinding{{Action: "action"}, {Action: "action"}}
	port.outer.ActionContractAddress = "action"
	if port.outerBinding() != nil {
		t.Fatal("ambiguous outer execution binding acquired tool authority")
	}
	if port.validOutcome(nil, nil) != nil {
		t.Fatal("missing native outcome acquired tool evidence")
	}
	if _, err := port.doAdmit(t.Context(), runtimecontract.ToolActionRequest{}); err == nil {
		t.Fatal("invalid tool request reached port state")
	}
	var snapshot binding.RuntimeSnapshotV1
	if err := failSchedulerState(&snapshot, "missing"); err == nil {
		t.Fatal("missing scheduler state acquired a failed lifecycle")
	}
	if toolParent(emptyToolLedger{}, 0) != nil {
		t.Fatal("missing dispatch claim acquired tool parent authority")
	}
	if _, err := withToolEvents([]json.RawMessage{json.RawMessage(`{`)}, port, nil); err == nil {
		t.Fatal("unreadable predecessor history acquired tool events")
	}
	if compact := compactToolResult(map[string]any{"omitted": nil, "retained": "value"}); len(compact) != 1 || compact["retained"] != "value" {
		t.Fatal("null result metadata was not omitted")
	}
	driver := &workflowDriver{invocations: make([]*workflowInvocation, workflowStepBudget)}
	if _, err := driver.newWorkflowInvocation("root", workflowEntry{}, nil, ""); err == nil {
		t.Fatal("exhausted invocation budget admitted another workflow")
	}
}

func TestMixedAdmissionRequiresAnOwnerAndRetainedComposition(t *testing.T) {
	record := pendingStore(t, stateRunning).records[interruptedID]
	owner := new(runtimeOwner)
	if invocation, err := owner.prepareMixedInvocation(t.Context(), nil, nil, record, provider.SnapshotState{}); err == nil || invocation != nil {
		t.Fatal("missing owner generation admitted a mixed invocation")
	}
	owner.generation = 1
	if invocation, err := owner.prepareMixedInvocation(t.Context(), nil, nil, record, provider.SnapshotState{}); !errors.Is(err, provider.ErrConflict) || invocation != nil {
		t.Fatal("missing time state admitted a mixed invocation", err)
	}
	var snapshot binding.RuntimeSnapshotV1
	if err := json.Unmarshal([]byte(`{"time_model_state":{}}`), &snapshot); err != nil {
		t.Fatal(err)
	}
	owner.mixedRuntime = &mixedRuntimeInstallation{runID: "run"}
	if invocation, err := owner.prepareMixedInvocation(t.Context(), nil, nil, record, provider.SnapshotState{Snapshot: snapshot}); !errors.Is(err, provider.ErrConflict) || invocation != nil {
		t.Fatal("missing composition state admitted a mixed invocation", err)
	}
	if _, err := owner.mixedRequest(record, new(mixedRuntimeBackend), 1); err == nil {
		t.Fatal("incomplete binding acquired a mixed request")
	}
	if err := json.Unmarshal([]byte(`{"mixed_composition_states":{"run":{}}}`), &snapshot); err != nil {
		t.Fatal(err)
	}
	if result, err := owner.initialMixedComposition(snapshot, "operation"); !errors.Is(err, provider.ErrConflict) || result.Success {
		t.Fatal("initialization replaced an existing composition", err)
	}
}

func TestContinuationRequiresAnAppliedParentAndKnownPhase(t *testing.T) {
	record := pendingStore(t, stateRunning).records[interruptedID]
	if proof := controlAppliedEffectCandidate(controlEvaluation{origin: record}, nil, record, nil); len(proof.Outcome) != 0 || len(proof.Evaluation) != 0 {
		t.Fatal("independent claim acquired a parent effect proof")
	}
	if proof := readAppliedEffectProof(controlEvaluation{}, record, nil); len(proof.Outcome) != 0 || len(proof.Evaluation) != 0 {
		t.Fatal("running claim acquired a completed effect proof")
	}
	if admitted, applied := new(runtimeOwner).controlParentState(t.Context(), "participant", record); admitted || applied {
		t.Fatal("provisioning claim established a participant control parent")
	}
	if controlContinuationRunnable(map[string]any{keyPhase: "unknown"}, policyPermit, policyPermit, nil, true, true) {
		t.Fatal("unknown effect phase became runnable")
	}
}
