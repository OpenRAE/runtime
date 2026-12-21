package control

import (
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/experiment"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestVerifiedNativeActionCannotSupplyOtherParticipantCapabilities(t *testing.T) {
	adapter := nativeActionRuntime{result: runtimecontract.ApplyResult{Success: true}}
	ctx := t.Context()
	for name, call := range map[string]func() (runtimecontract.ApplyResult, error){
		"initialize": func() (runtimecontract.ApplyResult, error) {
			return adapter.Initialize(ctx, runtimecontract.EpisodeInitializeRequest{}, binding.RuntimeSnapshotV1{})
		},
		"reset": func() (runtimecontract.ApplyResult, error) {
			return adapter.Reset(ctx, runtimecontract.EpisodeResetRequest{}, binding.RuntimeSnapshotV1{})
		},
		"restart": func() (runtimecontract.ApplyResult, error) {
			return adapter.Restart(ctx, runtimecontract.EpisodeRestartRequest{}, binding.RuntimeSnapshotV1{})
		},
		"terminate": func() (runtimecontract.ApplyResult, error) {
			return adapter.Terminate(ctx, runtimecontract.EpisodeTerminateRequest{}, binding.RuntimeSnapshotV1{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			if result, err := call(); err == nil || result.Success {
				t.Fatal("an action result granted an unrelated lifecycle capability", err)
			}
		})
	}
	if value, err := adapter.Status(ctx); err == nil || value != nil {
		t.Fatal("an action result supplied status authority", err)
	}
	if value, err := adapter.Results(ctx); err == nil || value != nil {
		t.Fatal("an action result supplied result authority", err)
	}
	if value, err := adapter.History(ctx); err == nil || value != nil {
		t.Fatal("an action result supplied history authority", err)
	}
}

func TestMixedLifecycleFailuresCannotPublishAnUnclaimedEffect(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		fixture := newMixedDispatchCase(t, mixedDispatchFixture, nil, false)
		injectFaults(fixture.owner, failure)
		_, err := fixture.initialize(t, fixture.identity, "mixed-lifecycle-failure")
		if !failure.injected() && fixture.runtime.initializes != 1 {
			t.Fatalf("healthy mixed lifecycle applied %d times", fixture.runtime.initializes)
		}
		return err
	})
}

func TestMixedEvidenceRequiresItsInstalledOwnerAndCrossing(t *testing.T) {
	ctx := t.Context()
	owner := new(runtimeOwner)
	for _, installed := range []*mixedRuntimeInstallation{nil, {}} {
		owner.mixedRuntime = installed
		if port, err := owner.nativeActionProvider(runtimecontract.ApplyResult{Success: true})(ctx, binding.RuntimeSnapshotV1{}); err == nil || port != nil {
			t.Fatal("missing committed edge granted native participant authority", err)
		}
	}
	if _, err := owner.mixedRuntime.lifecycleDispatch(unreadableSnapshot(t), nil, "participant", ParticipantCommandInput{}); err == nil {
		t.Fatal("unreadable composition supplied a lifecycle dispatch")
	}
	if _, err := owner.mixedRuntime.lifecycleEvents(unreadableSnapshot(t), mixedLifecycle{}, "operation"); err == nil {
		t.Fatal("unreadable composition supplied lifecycle evidence")
	}
	if _, err := owner.transitionMixedParticipant(ctx, nil, ParticipantTransition{}, "key", nil); err == nil {
		t.Fatal("missing participant command acquired a mixed claim")
	}
	if _, err := owner.initialMixedComposition(binding.RuntimeSnapshotV1{}, "operation"); err == nil {
		t.Fatal("missing initial phase established composition state")
	}
	owner.mixedRuntime = nil
	if _, err := owner.initialMixedComposition(binding.RuntimeSnapshotV1{}, "operation"); err == nil {
		t.Fatal("missing installation established composition state")
	}
}

func TestMixedStagesRequireReadableControlAndOutcomeEvidence(t *testing.T) {
	ctx := t.Context()
	owner := new(runtimeOwner)
	if err := owner.requireEdgeCrossing(nil, CrossingCut{}, runtimecontract.ParticipantActionInput{}); err == nil {
		t.Fatal("missing crossing established an admitted edge")
	}
	cut := CrossingCut{Decision: new(binding.ParticipantCrossingOccurrenceV1)}
	if err := owner.requireEdgeCrossing(nil, cut, runtimecontract.ParticipantActionInput{}); err == nil {
		t.Fatal("missing final-sink audit established an admitted edge")
	}
	var response binding.BackendOperationResponseV1
	corruptRawField(t, &response.Message)
	if err := owner.acceptMixedResponse(ctx, nil, response); err == nil {
		t.Fatal("unreadable response reached the retained invocation")
	}
	if new(mixedInvocation).resultReference() != nil || (&mixedInvocation{outcome: &response}).resultReference() != nil {
		t.Fatal("missing or unreadable outcome supplied a native result reference")
	}
	if _, err := new(mixedInvocation).observationControl(); err == nil {
		t.Fatal("absent automatic control granted stage observation")
	}
	if err := owner.checkMixedStages(nil, nil, nil); err == nil {
		t.Fatal("missing stage reports supplied effect evidence")
	}
}

func TestMixedEdgesRequireOneActiveMatchingRoute(t *testing.T) {
	installed := new(mixedRuntimeInstallation)
	if _, err := installed.actionEdge(nil, map[string]any{"provider_component_id": "source"}, map[string]any{"provider_component_id": "destination"}); err == nil {
		t.Fatal("missing route granted a cross-component action")
	}
	if value := withoutNullMembers("literal"); value != "literal" {
		t.Fatal("normalization changed a non-object fragment")
	}
	fixture := newMixedDispatchCase(t, mixedDispatchFixture, nil, false)
	cut := CrossingCut{
		Decision: new(binding.ParticipantCrossingOccurrenceV1),
		Audit: provider.AuditEvent{Details: map[string]any{
			"flow_final_disposition": policyPermit, "flow_sink_decision_id": "decision",
		}},
	}
	if err := fixture.owner.requireEdgeCrossing(nil, cut, runtimecontract.ParticipantActionInput{}); err == nil {
		t.Fatal("unadmitted crossing fragments granted a route")
	}
}

func TestTrialRunArchiveDoesNotGrantStudyOrSourceAuthority(t *testing.T) {
	archive := trialRunArchive{}
	if err := archive.WriteSources(t.Context(), experiment.RecordSource{}); err == nil {
		t.Fatal("run archive granted source publication")
	}
	if err := archive.WriteStudy(t.Context(), binding.ExperimentStudyV1{}); err == nil {
		t.Fatal("run archive granted study publication")
	}
	if _, err := archive.ReadStudy(t.Context(), "study", "version"); err == nil {
		t.Fatal("run archive supplied a study")
	}
}
