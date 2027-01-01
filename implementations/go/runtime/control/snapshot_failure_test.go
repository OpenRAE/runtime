package control

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func unreadableSnapshot(t *testing.T) binding.RuntimeSnapshotV1 {
	t.Helper()
	var snapshot binding.RuntimeSnapshotV1
	if err := setField(&snapshot.Metadata, map[string]json.RawMessage{"fixture": json.RawMessage(`null`)}); err != nil {
		t.Fatal(err)
	}
	metadata, _ := snapshot.Metadata.Value()
	metadata["fixture"] = json.RawMessage(`{`)
	return snapshot
}

func TestSnapshotWritersRefuseUnreadableRetainedState(t *testing.T) {
	for name, write := range map[string]func(binding.RuntimeSnapshotV1) error{
		"workflow installation": func(snapshot binding.RuntimeSnapshotV1) error {
			_, _, err := installWorkflowEntries(snapshot, nil)
			return err
		},
		"workflow result": func(snapshot binding.RuntimeSnapshotV1) error {
			_, err := renderWorkflow(snapshot, "orchestration.workflow.flow", nil, nil)
			return err
		},
		"behavior history": func(snapshot binding.RuntimeSnapshotV1) error {
			_, err := appendBehaviorEvents(snapshot, "participants.agent", nil)
			return err
		},
		"terminal assessments": func(snapshot binding.RuntimeSnapshotV1) error {
			_, err := withTerminalAssessments(snapshot, "participants.agent", nil)
			return err
		},
		"outcome history": func(snapshot binding.RuntimeSnapshotV1) error {
			_, err := appendOutcomeReport(snapshot, "participants.agent", nil)
			return err
		},
		"control history": func(snapshot binding.RuntimeSnapshotV1) error {
			_, err := putControlHistory(snapshot, "participants.agent", nil)
			return err
		},
		"resource throttle": func(snapshot binding.RuntimeSnapshotV1) error {
			_, err := throttleSchedulingResources(snapshot, "policy", resourceReservationDemand{}, "operation", 0)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := unreadableSnapshot(t)
			err := write(snapshot)
			if _, invalid := errors.AsType[*json.MarshalerError](err); !invalid {
				t.Fatalf("unreadable retained state returned %v, want serialization failure", err)
			}
			metadata, _ := snapshot.Metadata.Value()
			if string(metadata["fixture"]) != "{" {
				t.Fatal("writer changed its rejected predecessor")
			}
		})
	}
}

func TestSchedulingMergeRefusesEachUnreadableInput(t *testing.T) {
	for index := range 3 {
		inputs := [3]binding.RuntimeSnapshotV1{}
		inputs[index] = unreadableSnapshot(t)
		if _, err := mergeSchedulingSnapshot(inputs[0], inputs[1], inputs[2]); err == nil {
			t.Fatalf("unreadable merge input %d was accepted", index)
		}
	}
}

func TestSnapshotWritersRefuseUnserializableNewContent(t *testing.T) {
	broken := json.RawMessage(`{`)
	for name, write := range map[string]func() error{
		"workflow entry": func() error {
			_, _, err := installWorkflowEntries(binding.RuntimeSnapshotV1{}, []workflowEntry{{
				Address: "orchestration.workflow.flow", Action: "create", Payload: map[string]json.RawMessage{"invalid": broken},
			}})
			return err
		},
		"workflow result": func() error {
			_, err := renderWorkflow(binding.RuntimeSnapshotV1{}, "orchestration.workflow.flow", broken, nil)
			return err
		},
		"workflow event": func() error {
			_, err := renderWorkflow(binding.RuntimeSnapshotV1{}, "orchestration.workflow.flow", map[string]any{}, []any{broken})
			return err
		},
		"behavior event": func() error {
			_, err := appendBehaviorEvents(binding.RuntimeSnapshotV1{}, "participants.agent", []any{broken})
			return err
		},
		"outcome report": func() error {
			_, err := appendOutcomeReport(binding.RuntimeSnapshotV1{}, "participants.agent", map[string]any{"invalid": broken})
			return err
		},
		"control event": func() error {
			_, err := putControlHistory(binding.RuntimeSnapshotV1{}, "participants.agent", []json.RawMessage{broken})
			return err
		},
		"scheduling state": func() error {
			var snapshot binding.RuntimeSnapshotV1
			return persistSchedulingState(&snapshot, "policy", map[string]any{"invalid": broken})
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := write(); err == nil {
				t.Fatal("unserializable content was accepted")
			}
		})
	}
}
