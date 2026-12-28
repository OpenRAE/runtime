package control

import (
	"encoding/json"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

type schedulingOccupancy struct {
	reserved, inFlight, capacity int64
}

// schedulingBudgetOccupancy returns the authoritative concurrency projection.
// A nil projection preserves the legacy service-owned concurrency accounting.
func schedulingBudgetOccupancy(snapshot binding.RuntimeSnapshotV1, scope string) (*schedulingOccupancy, error) {
	services, _ := snapshot.ParticipantExecutionServices.Value()
	service := services[scope]
	refs, _ := service.ResourceBudgetStateRefs.Value()
	states, _ := snapshot.ParticipantResourceBudgetStates.Value()
	var projection *schedulingOccupancy
	for _, ref := range refs {
		state, found := states[ref]
		if !found {
			return nil, resourceReservationConflict()
		}
		raw, _ := state.ResourceKind.Value()
		var kind string
		if json.Unmarshal(raw, &kind) != nil || kind != "concurrent_actions" {
			continue
		}
		if projection != nil || !sameWire(service.Generation, state.Generation) {
			return nil, resourceReservationConflict()
		}
		reserved, e1 := resourceFieldNumber(state.Reserved)
		inFlight, e2 := resourceFieldNumber(state.CurrentUse)
		capacity, e3 := resourceFieldNumber(state.Limit)
		if e1 != nil || e2 != nil || e3 != nil || inFlight > capacity || reserved > capacity-inFlight {
			return nil, resourceReservationConflict()
		}
		projection = &schedulingOccupancy{reserved: reserved, inFlight: inFlight, capacity: capacity}
	}
	return projection, nil
}

func schedulingServiceHasHold(inFlight, reserved int64, budgeted bool) bool {
	return inFlight > 0 || budgeted && reserved > 0
}

// schedulingClaimOccupancy projects a governed budget or keeps the legacy slot claim.
func schedulingClaimOccupancy(snapshot binding.RuntimeSnapshotV1, scope string, legacy schedulingOccupancy) (*schedulingOccupancy, error) {
	projection, err := schedulingBudgetOccupancy(snapshot, scope)
	if err != nil {
		return nil, err
	}
	if projection == nil {
		return &legacy, nil
	}
	return projection, nil
}
