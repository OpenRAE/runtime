package control

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"

	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestRetainedCarrierFailuresStopBeforeExternalCalls(t *testing.T) {
	p := new(runtimeOwner)
	broken := json.RawMessage(`{`)
	snapshot := unreadableSnapshot(t)
	var request binding.BackendOperationRequestV1
	corruptRawField(t, &request.WorkflowStep)
	policy := scheduledPolicy{raw: broken, Profile: autonomousV3}
	for name, call := range map[string]func() error{
		"worker delivery":        func() error { _, err := p.bindDelivery(t.Context(), providerAttempt{request: request}); return err },
		"scheduling policy":      func() error { _, err := new(schedulingInstallation).policyDigest(policy); return err },
		"scheduling service":     func() error { _, err := expectedSchedulingService(policy, "", nil); return err },
		"scheduling measurement": func() error { _, err := p.schedulingMeasurementRequirements(policy); return err },
		"scheduling episode reset": func() error {
			return p.resetSchedulingEpisode(t.Context(), "p", "episode", 0, &runtimecontract.ApplyResult{Snapshot: snapshot})
		},
		"resource policy setup": func() error { return new(resourceSetup).initializePolicy(policy) },
		"initial mixed state": func() error {
			owner := &runtimeOwner{mixedRuntime: new(mixedRuntimeInstallation)}
			_, err := owner.initialMixedComposition(snapshot, "")
			return err
		},
		"retained mixed state":   func() error { _, err := new(mixedRuntimeInstallation).state(snapshot); return err },
		"episode snapshot":       func() error { return new(participantEpisodeInstallation).requireSnapshot(snapshot) },
		"flow crossing snapshot": func() error { _, err := isolateFlowCrossing(CrossingCut{NextSnapshot: snapshot}, nil); return err },
		"control evaluation row": func() error {
			_, err := p.admitRetainedControlEvaluation(t.Context(), "p", map[string]json.RawMessage{"invalid": broken}, nil, nil)
			return err
		},
		"live evaluation row": func() error {
			_, err := p.admitLiveControlV2(t.Context(), controlStageCut{}, controlV2Record{document: map[string]any{"invalid": broken}})
			return err
		},
		"control support": func() error {
			_, err := controlContinuationID("evaluation", map[string]any{"invalid": broken})
			return err
		},
		"causal effect key": func() error {
			_, _, err := retainedControlAppliedEffect(controlEvaluation{}, nil, nil, map[string]any{"key": broken})
			return err
		},
		"causal realization content": func() error { _, err := controlEffectContentDigest(map[string]any{"invalid": broken}); return err },
		"workflow step result": func() error {
			var step binding.WorkflowStepResponseV1
			corruptRawField(t, &step.AttemptProvenance)
			_, err := providerStepResultDigest(step)
			return err
		},
		"scheduling digest":               func() error { _, err := schedulingSortedDigest(broken); return err },
		"scheduling digest finite values": func() error { _, err := schedulingSortedDigest(json.RawMessage(`1e9999`)); return err },
		"activity cursor":                 func() error { _, err := schedulingActivityCursorFor(policy, map[string]any{"index": true}); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("malformed retained carrier passed its ownership boundary")
			}
		})
	}
}

func TestRetainedCarrierRefusalPreservesUncertainty(t *testing.T) {
	p := new(runtimeOwner)
	var request binding.BackendOperationRequestV1
	corruptRawField(t, &request.WorkflowStep)
	result := p.dispatchLocalProvider(t.Context(), nil, effectRequest{}, providerAttempt{request: request}, nil)
	if result.state != stateIndeterminate {
		t.Fatal("unreadable provider request acquired a known outcome")
	}
	_, uncertain := p.admitConcurrentResult(scheduledDispatch{}, runtimecontract.ParticipantActionApplyResult{Snapshot: unreadableSnapshot(t)}, binding.RuntimeSnapshotV1{}, "")
	if !uncertain {
		t.Fatal("unreadable concurrent result acquired established state")
	}
	if new(mixedRuntimeInstallation).headEvent(unreadableSnapshot(t), nil) != nil {
		t.Fatal("unreadable history supplied a mixed head")
	}
	if deliveryAuthority(map[string]any{"participant_behaviors": map[string]any{"p": json.RawMessage(`{`)}}, "p") != nil {
		t.Fatal("unreadable behavior granted delivery authority")
	}
	var copyOut *json.RawMessage
	raw := json.RawMessage(`{`)
	if err := copyEffectCarrier(&raw, &copyOut); err == nil || copyOut != nil {
		t.Fatal("unreadable effect carrier escaped detachment")
	}
}

func TestTruthEntriesRequireMatchingIdentityAndObjectPayload(t *testing.T) {
	for _, raw := range []string{`{`, `{"address":"p","resource_type":"proposition","payload":true}`} {
		if _, err := truthEntryPayload(json.RawMessage(raw), "p", "proposition"); err == nil {
			t.Fatal("unreadable or wrongly shaped truth payload supplied evidence")
		}
	}
	if _, err := withTerminalAssessments(binding.RuntimeSnapshotV1{}, "p", nil); err == nil {
		t.Fatal("absent behavior supplied terminal assessments")
	}
	if _, _, _, err := interpretOutcomeCut(binding.RuntimeSnapshotV1{}, outcomeRule{}, ParticipantOutcomeRequest{ExpectedRevision: 1}); !errors.Is(err, provider.ErrConflict) {
		t.Fatal("absent outcome matched a nonzero expected revision", err)
	}
}

func TestSnapshotRefusalsCannotEstablishScopedChanges(t *testing.T) {
	bad := unreadableSnapshot(t)
	clean := binding.RuntimeSnapshotV1{}
	for _, pair := range [][2]binding.RuntimeSnapshotV1{{bad, clean}, {clean, bad}} {
		if scopedParticipantActionChange(pair[0], pair[1], "p", []string{"p"}) || scopedEpisodeChange(pair[0], pair[1], "p", []string{"p"}) {
			t.Fatal("unreadable snapshot established a scoped change")
		}
	}
	owner := &runtimeOwner{mixedRuntime: new(mixedRuntimeInstallation)}
	if owner.mixedRecoveryAttempt(bad, "operation") != nil || matchesSnapshotDigest(bad, "digest") || owner.snapshotCredentialsProtected(bad) {
		t.Fatal("unreadable retained state supplied recovery, identity or protected credentials")
	}
	run := &schedulingRun{snapshot: bad}
	if err := owner.runConcurrentDue(t.Context(), scheduledPolicy{}, nil, run, nil); err != nil || !run.failed {
		t.Fatal("unreadable concurrent predecessor was not diagnosed", err)
	}
	for name, call := range map[string]func() error{
		"workflow policy source":         func() error { return owner.loadWorkflowPolicies(new(workflowEntry), json.RawMessage(`{`)) },
		"workflow policy candidate":      func() error { return owner.bindWorkflowPolicy(new(workflowEntry), "scope", nil, json.RawMessage(`{`)) },
		"request commitment source":      func() error { _, err := owner.requestCommitment("operation", json.RawMessage(`{`), nil); return err },
		"request commitment predecessor": func() error { _, err := owner.requestCommitment("operation", map[string]any{}, &bad); return err },
		"scheduling reset predecessor":   func() error { _, err := owner.schedulingResetProjection(bad, clean, ""); return err },
		"scheduling reset candidate":     func() error { _, err := owner.schedulingResetProjection(clean, bad, ""); return err },
		"mixed transition predecessor": func() error {
			_, err := owner.evaluateMixedTransition(t.Context(), "transition", nil, bad, nil)
			return err
		},
		"trial encoding":            func() error { _, err := trialCarrier(json.RawMessage(`{`), snapshotLimits()); return err },
		"runtime decision":          func() error { _, err := runtimeDecisionFrom(json.RawMessage(`{`)); return err },
		"closed request projection": func() error { _, err := closedRequestProjection("unknown", json.RawMessage(`{`)); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("unreadable input crossed its snapshot or policy boundary")
			}
		})
	}
}

func TestEffectOperationCopiesRejectEachUnreadableCarrier(t *testing.T) {
	var view binding.ParticipantStatusViewV1
	corruptRawField(t, &view.EpisodeId)
	var application binding.ParticipantInjectApplicationV1
	corruptRawField(t, &application.Control)
	var request binding.InjectTriggerRequestV1
	corruptRawField(t, &request.InputRef)
	for name, input := range map[string]EffectOperation{"view": {View: &view}, "delivery": {InjectApplication: &application}, "inject": {InjectRequest: &request}} {
		t.Run(name, func(t *testing.T) {
			if _, err := copyEffectOperation(input); err == nil {
				t.Fatal("unreadable effect input escaped detachment")
			}
		})
	}
	participant := "participants.agent"
	copied, err := copyEffectOperation(EffectOperation{ParticipantAddress: &participant})
	if err != nil || copied.ParticipantAddress == &participant || *copied.ParticipantAddress != participant {
		t.Fatal("participant effect identity was not detached", err)
	}
	owner := new(runtimeOwner)
	if _, _, _, err = owner.directedViewSubject(view, provider.SnapshotState{}, participant); err == nil {
		t.Fatal("unreadable view acquired a directed subject")
	}
	var response binding.BackendOperationResponseV1
	corruptRawField(t, &response.Message)
	if _, _, err = workerResponse(response); err == nil {
		t.Fatal("unreadable provider response escaped worker detachment")
	}
	var occurrence binding.ParticipantCrossingOccurrenceV1
	corruptRawField(t, &occurrence.Confidence)
	if _, err = crossingTransformationEvent(CrossingIntent{}, crossingPolicyCut{}, occurrence); err == nil {
		t.Fatal("unreadable predecessor supplied a transformation event")
	}
}

func TestControlEffectsRequireAnInstalledMatchingOwner(t *testing.T) {
	p := new(runtimeOwner)
	if (controlEffectIdentity{}).ScopeRef() != "" {
		t.Fatal("empty identity acquired an authorization scope")
	}
	if p.controlWorldInjectMatches(boundControlEffect{}) || controlDeliveryMatches(boundControlEffect{}) {
		t.Fatal("missing owner or application authorized an inject")
	}
	if p.controlEffectMatches(t.Context(), boundControlEffect{operation: EffectOperation{Kind: InjectEffect}, target: map[string]any{keyKind: "unrelated"}}, controlEffectIdentity{}) {
		t.Fatal("different operation kinds matched")
	}
	if p.controlEffectMatches(t.Context(), boundControlEffect{target: map[string]any{keyKind: ""}}, controlEffectIdentity{}) {
		t.Fatal("unknown operation kind matched")
	}
	if p.controlInterventionMatches(t.Context(), boundControlEffect{}, controlEffectIdentity{}) {
		t.Fatal("absent control installation granted intervention authority")
	}
	if p.validControlOperationChanges(nil, provider.OperationChanges{SnapshotRevision: new(int64(-1))}) {
		t.Fatal("negative snapshot revision acquired a valid change set")
	}
}
