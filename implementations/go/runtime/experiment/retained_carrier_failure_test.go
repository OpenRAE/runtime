package experiment

import (
	"encoding/json"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func TestExperimentHelpersRefuseUnreadableRetainedCarriers(t *testing.T) {
	c := runtimeCoordinator(t, newRuntime(t, &testHost{}, &testJournal{}))
	var plan binding.AdmittedTrialPlanV1
	corruptBoundaryField(t, &plan.ReplacementPolicy)
	var task binding.ExperimentTaskV1
	corruptBoundaryField(t, &task.ApparatusConstraints)
	var receipt binding.OperationReceiptV1
	if err := receipt.Context.UnmarshalJSON([]byte(`{"parent_operation_id":{}}`)); err != nil {
		t.Fatal(err)
	}
	scope, _ := receipt.Context.Value()
	parent, _ := scope.ParentOperationId.Value()
	parent[0] = '['
	var run binding.ExperimentRunV1
	corruptBoundaryField(t, &run.Traceability)
	source := RecordSource{Plan: plan, Attempts: []Decision{}}
	attempt, makeErr := makeDecision(attemptSchema, map[string]any{termExperimentID: c.id, termPlanEntryID: c.slots[0].entry.PlanEntryID, termRunID: c.slots[0].entry.RunID, termExecutionAttemptID: "attempt:fixture", termAttempt: 1, termStartedAt: "2026-01-01T00:00:00Z", termDeadline: "2026-01-01T00:01:00Z"})
	if makeErr != nil {
		t.Fatal(makeErr)
	}
	source.Attempts = []Decision{attempt}
	for name, call := range map[string]func() error{
		"empty attempt history": func() error { _, err := assembleRunPayload(RecordSource{}, RunMetadata{}, task); return err },
		"run source plan":       func() error { _, err := assembleRunPayload(source, RunMetadata{}, task); return err },
		"run model":             func() error { _, err := assembleRun(source, RunMetadata{}, task); return err },
		"task metadata":         func() error { _, err := completeMetadata(RunMetadata{}, task); return err },
		"run accounting plan":   func() error { return validateRunAccounting(source, binding.ExperimentRunV1{}) },
		"plan slots":            func() error { _, err := c.planSlots(t.Context(), plan, ""); return err },
		"replacement plan": func() error {
			owner := &coordinator{options: Options{Inputs: c.options.Inputs}}
			owner.options.Inputs.Plan = plan
			return owner.requireReplacement(t.Context())
		},
		"source receipt detachment": func() error {
			_, err := detachSource(RecordSource{Plan: c.slots[0].plan, Realization: c.slots[0].realization, OperationReceipts: []binding.OperationReceiptV1{receipt}})
			return err
		},
		"result receipt": func() error {
			_, err := resultReceipts(RecordSource{OperationReceipts: []binding.OperationReceiptV1{receipt}, OperationRefs: map[string][]string{"attempt": {}}}, "attempt")
			return err
		},
		"result evidence": func() error {
			e := mutatedBoundaryObservation(t, "evidence")
			return validateResultEvidence("run", e.Evidence)
		},
		"handoff runtime value": func() error { _, err := checkedHandoff("trial-outcome-v1", json.RawMessage(`{`)); return err },
		"handoff schema":        func() error { _, err := checkedHandoff("trial-outcome-v1", map[string]any{}); return err },
		"assignment schema":     func() error { _, err := checkedHandoff("assigned-trial-v1", map[string]any{}); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("malformed retained carrier acquired experiment authority")
			}
		})
	}
	if assignmentDigest(map[string]any{"invalid": json.RawMessage(`{`)}) != "" {
		t.Fatal("invalid assignment acquired a digest")
	}
	if versionKey(termRun, map[string]any{termRunID: json.RawMessage(`{`)}) != "" {
		t.Fatal("invalid version identity acquired a key")
	}
	if err := retainVersion(map[string]any{}, termRun, map[string]any{termRunID: json.RawMessage(`{`)}); err == nil {
		t.Fatal("invalid version identity was retained")
	}
	if resultReceiptView(&binding.TrialCleanupReceiptV1{CleanStateClaim: run.Traceability}) != nil {
		t.Fatal("unreadable cleanup receipt supplied evidence")
	}
}

func TestRecordEligibilityExcludesIncompleteAndReplaceableRuns(t *testing.T) {
	for _, run := range []map[string]any{{"record_state": "partial"}, {"run_status": "invalidated"}, {"run_status": "superseded"}, {"outcome_status": "not-evaluated"}} {
		if analysisEligible(run, nil, nil, "") {
			t.Fatal("ineligible run entered analysis")
		}
	}
	run := map[string]any{"run_status": "failed"}
	plan := map[string]any{"replacement_policy": map[string]any{"max_replacements": json.Number("1"), "replace_on": []any{"failed"}}}
	if analysisEligible(run, plan, nil, "") {
		t.Fatal("replaceable run entered analysis")
	}
}
