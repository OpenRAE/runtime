package control

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

const concurrencyBudgetRef = executionScope + ".resource-budget-state.concurrency"

func budgetExecutionSnapshot(t *testing.T) binding.RuntimeSnapshotV1 {
	t.Helper()
	var reference struct {
		Before binding.RuntimeSnapshotV1 `json:"before"`
	}
	if err := json.Unmarshal(readTestdata(t, "resource-due.json"), &reference); err != nil {
		t.Fatal(err)
	}
	return reference.Before
}

func heldBudgetExecution(t *testing.T) binding.RuntimeSnapshotV1 {
	t.Helper()
	before := budgetExecutionSnapshot(t)
	reserved, err := reserveSchedulingResources(before, executionScope, []resourceReservationDemand{{StateRef: concurrencyBudgetRef, Amount: "1"}}, "held-action", 0)
	if err != nil {
		t.Fatal(err)
	}
	held, err := reserveSchedulingExecution(reserved, executionInput(executionScope, 0))
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func checkBudgetService(t *testing.T, snapshot binding.RuntimeSnapshotV1, reserved, flight int64, quiescent bool) {
	t.Helper()
	services, _ := snapshot.ParticipantExecutionServices.Value()
	service := services[executionScope]
	r, e1 := resourceFieldNumber(service.Reserved)
	f, e2 := resourceFieldNumber(service.InFlight)
	q, _ := service.Quiescent.Value()
	if e1 != nil || e2 != nil || r != reserved || f != flight || q != quiescent {
		t.Fatalf("service reserved=%d in_flight=%d quiescent=%v errors=%v,%v", r, f, q, e1, e2)
	}
	validator, err := admission.New()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = validator.CheckPortable("runtime-snapshot-v1", raw, snapshotLimits()); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulingBudgetProjectionRetainsCapacityAndProgress(t *testing.T) {
	held := heldBudgetExecution(t)
	checkBudgetService(t, held, 1, 0, false)
	states, _ := held.ParticipantAutonomousExecutionStates.Value()
	flight, _ := resourceFieldNumber(states[schedulingStateKey(executionScope, executionParticipant)].InFlight)
	if flight != 1 {
		t.Fatal("budget projection erased outstanding scheduler work")
	}
	// An idle peer still cannot take the capacity held by this action.
	peer := "participant.behavior.peer"
	occupied := editExecutionDocument(t, held, func(_, states map[string]any) {
		row := maps.Clone(asObject(states[schedulingStateKey(executionScope, executionParticipant)]))
		row[keyParticipantAddress], row[keyInFlight] = peer, 0
		states[schedulingStateKey(executionScope, peer)] = row
	})
	input := executionInput(executionScope, 0)
	input.ParticipantAddress = peer
	if got, err := reserveSchedulingExecution(occupied, input); err == nil || !sameWire(got, occupied) {
		t.Fatal("peer took held capacity or refusal changed the snapshot")
	}
	// The durable representation must keep the hold after a restart.
	var restored binding.RuntimeSnapshotV1
	raw, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	checkBudgetService(t, restored, 1, 0, false)
	if _, err = reserveSchedulingExecution(restored, executionInput(executionScope, 0)); err == nil {
		t.Fatal("replay reserved the action twice")
	}
}

func TestSchedulingBudgetProjectionSettlesOrKeepsTheHold(t *testing.T) {
	for _, release := range []bool{true, false} {
		checkSchedulingBudgetSettlement(t, release)
	}
}

func checkSchedulingBudgetSettlement(t *testing.T, release bool) {
	t.Helper()
	held := heldBudgetExecution(t)
	if release {
		var err error
		held, err = releaseSchedulingResources(held, "held-action", 0, []string{"evidence:release"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := releaseSchedulingExecution(&held, executionInput(executionScope, 0)); err != nil {
		t.Fatal(err)
	}
	if release {
		checkBudgetService(t, held, 0, 0, true)
	} else {
		checkBudgetService(t, held, 1, 0, false)
	}
	if err := releaseSchedulingExecution(&held, executionInput(executionScope, 0)); err == nil {
		t.Fatal("scheduler permit released twice")
	}
	if !release {
		if _, err := reserveSchedulingExecution(held, executionInput(executionScope, 0)); err == nil {
			t.Fatal("idle scheduler bypassed the retained budget hold")
		}
	}
}

func TestSchedulingBudgetProjectionRejectsInvalidAuthority(t *testing.T) {
	for name, edit := range map[string]func(map[string]any, map[string]any){
		"missing state": func(_, states map[string]any) { delete(states, concurrencyBudgetRef) },
		"duplicate concurrency": func(service, _ map[string]any) {
			service["resource_budget_state_refs"] = []string{concurrencyBudgetRef, concurrencyBudgetRef}
		},
		"stale generation":    func(_, states map[string]any) { asObject(states[concurrencyBudgetRef])[keyGeneration] = 1 },
		"missing reserved":    func(_, states map[string]any) { delete(asObject(states[concurrencyBudgetRef]), keyReserved) },
		"missing current use": func(_, states map[string]any) { delete(asObject(states[concurrencyBudgetRef]), keyCurrentUse) },
		"missing limit":       func(_, states map[string]any) { delete(asObject(states[concurrencyBudgetRef]), "limit") },
		"use exceeds limit":   func(_, states map[string]any) { asObject(states[concurrencyBudgetRef])[keyCurrentUse] = 2 },
		"reservation exceeds headroom": func(_, states map[string]any) {
			state := asObject(states[concurrencyBudgetRef])
			state[keyReserved], state[keyCurrentUse] = 1, 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := transportObject(budgetExecutionSnapshot(t))
			if err != nil {
				t.Fatal(err)
			}
			edit(asObject(asObject(doc["participant_execution_services"])[executionScope]), asObject(doc["participant_resource_budget_states"]))
			var snapshot binding.RuntimeSnapshotV1
			if err = encodeTo(doc, &snapshot); err != nil {
				t.Fatal(err)
			}
			if _, err = schedulingBudgetOccupancy(snapshot, executionScope); err == nil {
				t.Fatal("invalid budget projection accepted")
			}
		})
	}
}

func TestSchedulingBudgetProjectionUsesConfirmedOccupancy(t *testing.T) {
	doc, err := transportObject(budgetExecutionSnapshot(t))
	if err != nil {
		t.Fatal(err)
	}
	state := asObject(asObject(doc["participant_resource_budget_states"])[concurrencyBudgetRef])
	state[keyCurrentUse] = 1
	service := asObject(asObject(doc["participant_execution_services"])[executionScope])
	service[keyInFlight], service[stateQuiescent] = 1, false
	progress := asObject(asObject(doc["participant_autonomous_execution_states"])[schedulingStateKey(executionScope, executionParticipant)])
	progress[keyInFlight] = 1
	for _, pool := range asObject(doc["participant_resource_pool_states"]) {
		if allocation := asObject(asObject(asObject(pool)["allocations"])[concurrencyBudgetRef]); allocation != nil {
			allocation[keyCurrentUse] = 1
		}
	}
	var held binding.RuntimeSnapshotV1
	if err = encodeTo(doc, &held); err != nil {
		t.Fatal(err)
	}
	checkBudgetService(t, held, 0, 1, false)
	if err = releaseSchedulingExecution(&held, executionInput(executionScope, 0)); err != nil {
		t.Fatal(err)
	}
	checkBudgetService(t, held, 0, 1, false)
}

func TestSchedulingCapacityPreflightDoesNotClaimResources(t *testing.T) {
	before := budgetExecutionSnapshot(t)
	// Resource admission, rather than capacity preflight, owns this refusal.
	doc, err := transportObject(before)
	if err != nil {
		t.Fatal(err)
	}
	delete(asObject(doc["participant_resource_budget_states"]), concurrencyBudgetRef)
	var snapshot binding.RuntimeSnapshotV1
	if err = encodeTo(doc, &snapshot); err != nil {
		t.Fatal(err)
	}
	original, err := isolatedSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = checkSchedulingExecutionCapacity(snapshot, executionInput(executionScope, 0)); err != nil {
		t.Fatal(err)
	}
	if !sameWire(snapshot, original) {
		t.Fatal("capacity preflight changed the snapshot")
	}
	if _, err = reserveSchedulingExecution(snapshot, executionInput(executionScope, 0)); err == nil {
		t.Fatal("actual claim ignored missing budget authority")
	}
	if err = checkSchedulingExecutionCapacity(heldBudgetExecution(t), executionInput(executionScope, 0)); err == nil {
		t.Fatal("capacity preflight ignored occupied execution")
	}
}
