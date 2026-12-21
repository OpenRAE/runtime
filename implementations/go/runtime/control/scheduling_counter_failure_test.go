package control

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestSchedulingCountersRefuseMalformedAndOverflowingState(t *testing.T) {
	malformed := map[string]any{"attempted_actions": true}
	due := dueContext{policy: scheduledPolicy{Profile: autonomousV1, Attempts: json.Number("2"), Actions: []string{"action"}}, period: 1}
	for name, call := range map[string]func() error{
		"cursor":   func() error { _, err := dueCursorOf(malformed); return err },
		"instance": func() error { _, err := scheduledInstance(due, malformed); return err },
		"activity instance": func() error {
			other := due
			other.policy.Profile = autonomousV3
			_, err := scheduledInstance(other, nil)
			return err
		},
		"action":         func() error { _, err := scheduledAction(due, malformed); return err },
		"missing action": func() error { _, err := scheduledAction(due, map[string]any{"next_action_index": 2}); return err },
		"next state":     func() error { _, err := nextScheduledState(due, malformed, "instance", true, false); return err },
		"attempt overflow": func() error {
			_, err := nextScheduledState(due, map[string]any{"attempted_actions": int64(math.MaxInt64)}, "instance", true, false)
			return err
		},
		"tick overflow": func() error {
			_, err := nextScheduledState(due, map[string]any{"next_tick": int64(math.MaxInt64)}, "instance", true, false)
			return err
		},
		"attempt limit": func() error {
			bad := due
			bad.policy.Attempts = json.Number("invalid")
			_, err := nextScheduledState(bad, nil, "instance", true, false)
			return err
		},
		"participant limit": func() error {
			bad := due
			bad.policy.Attempts = json.Number("invalid")
			return new(runtimeOwner).runParticipantDue(t.Context(), bad, new(schedulingRun), nil)
		},
		"missing participant state": func() error { return new(runtimeOwner).runParticipantDue(t.Context(), due, new(schedulingRun), nil) },
		"capacity limit": func() error {
			return new(runtimeOwner).blockSchedulingCapacity(scheduledPolicy{Attempts: json.Number("invalid")}, 0, new(schedulingRun))
		},
		"invalid cadence coordinates": func() error { _, err := nextSchedulingCadence(-1, 1, 0); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("malformed or overflowing counters acquired a schedulable state")
			}
		})
	}
	run := new(schedulingRun)
	if dueNow(dueCursor{Lifecycle: stateRunning, Next: 1}, dueContext{tick: 2}, 3, run) || !run.failed {
		t.Fatal("missed cadence acquired an executable opportunity")
	}
	if got, err := optionalTick(nil); got != 0 || err != nil {
		t.Fatal("omitted start tick lost its default", err)
	}
}

func TestSchedulingCadenceRequiresOneUsableBoundConstraint(t *testing.T) {
	model := schedulingModel(t).View().TimeModel
	model.Constraints = slices.Clone(model.Constraints)
	if _, _, err := schedulingCadence(scheduledPolicy{}, model); err == nil {
		t.Fatal("absent cadence supplied a period")
	}
	for index, constraint := range model.Constraints {
		if constraint.Kind != "cadence" {
			continue
		}
		policy := scheduledPolicy{Clock: constraint.ClockAddress, Constraints: []string{constraint.Address}}
		model.Constraints[index].CadenceTicks = new(json.Number("0"))
		if _, _, err := schedulingCadence(policy, model); err == nil {
			t.Fatal("nonpositive cadence supplied a period")
		}
		model.Constraints[index].CadenceTicks = new(json.Number("1"))
		model.Constraints[index].StartTick = new(json.Number("invalid"))
		if _, _, err := schedulingCadence(policy, model); err == nil {
			t.Fatal("malformed cadence start supplied a valid constraint")
		}
		return
	}
	t.Fatal("fixture did not supply a cadence constraint")
}

func TestParticipantViewsRequireBoundRevisionsAndBoundedAudience(t *testing.T) {
	for _, ref := range []string{"", snapshotRevisionPrefix, snapshotRevisionPrefix + "x"} {
		if _, valid := participantSourceRevision(ref); valid {
			t.Fatal("invalid snapshot reference acquired a revision")
		}
	}
	if normalizeParticipantRevisionPaths(map[string]any{"source_snapshot_ref": "bad"}, participantRevisionPaths{}) == nil {
		t.Fatal("unbound source revision was normalized")
	}
	source := snapshotRevisionPrefix + "1"
	doc := map[string]any{"source_snapshot_ref": source, keyObservationPoint: source, "source_layers": []any{map[string]any{keyObservationPoint: source}}}
	if err := normalizeParticipantRevisionPaths(doc, participantRevisionPaths{observation: true}); err != nil {
		t.Fatal("observation-only reference required unrelated source evidence", err)
	}
	for _, request := range []ParticipantContextRequest{{ViewRef: "view", EpisodeID: strings.Repeat("x", 257)}, {ViewRef: "view", DerivationBasisRef: strings.Repeat("x", 257)}, {ViewRef: "view", PayloadRef: strings.Repeat("x", 257)}} {
		if validContextViewRequest(request) {
			t.Fatal("invalid optional reference acquired a context view")
		}
	}
	actor := admissionBoundaryIdentity{startupIdentity: "operator", audiences: make([]ParticipantAudienceBinding, 257)}
	if _, err := resolveViewAudience(actor, "p", nil); err == nil {
		t.Fatal("oversized audience bindings acquired a participant scope")
	}
	owner, _ := emptyOwner(t)
	view := owner.baseParticipantView("p", "", "status", 1)
	id, _ := view["view_id"].(string)
	if !strings.HasSuffix(id, ".current") {
		t.Fatal("view without an episode lost its current scope")
	}
}
