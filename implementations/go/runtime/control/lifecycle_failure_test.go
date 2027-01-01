package control

import (
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
)

// Every sweep must reach a successful control case after exercising each
// unavailable store or authority call. Refused calls must remain value-free.
func sweepLifecycleFailures(t *testing.T, scenario func(*testing.T, *faultPlan) error) {
	t.Helper()
	sweepFaults(t, func(t *testing.T, plan *faultPlan) error {
		t.Helper()
		err := scenario(t, plan)
		if !plan.injected() && err != nil {
			t.Fatalf("healthy lifecycle did not complete: %v", err)
		}
		return err
	})
}

func TestLifecycleFailuresBoundPlannerSubmission(t *testing.T) {
	for _, phase := range []PlanPhase{Provisioning, Orchestration, Evaluation} {
		t.Run(string(phase), func(t *testing.T) {
			sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
				t.Helper()
				owner, _, plan := plannerRuntimeSource(t, workflowTestSource)
				injectFaults(owner, failure)
				registered, err := owner.RegisterPlannerProducedPlan(t.Context(), plan)
				if err != nil {
					return err
				}
				command, err := PlanCommand(registered, phase, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = owner.Submit(t.Context(), startupIdentity("operator"), Request{Command: command, IdempotencyKey: "lifecycle-failure"})
				return err
			})
		})
	}
}

func TestLifecycleFailuresBoundRunAdvancement(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner, _, plan := plannerRuntime(t)
		injectFaults(owner, failure)
		actor := startupIdentity("operator")
		run, err := owner.Run(t.Context(), actor, owner.scope)
		if err != nil {
			return err
		}
		for range 10 {
			progress, advanceErr := run.AdvancePlan(t.Context(), actor, plan, "lifecycle-failure")
			if advanceErr != nil {
				return advanceErr
			}
			if progress.State == stateSucceeded {
				return nil
			}
		}
		if !failure.injected() {
			t.Fatal("healthy run did not reach its terminal state")
		}
		return nil
	})
}

func TestLifecycleFailuresBoundEpisodeInitialization(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner, store := emptyOwner(t)
		participant, err := stub.NewParticipantRuntimeWithConfiguration(stub.Configuration{Clock: testStartupClock})
		if err != nil {
			t.Fatal(err)
		}
		owner.target.components.Participant = participant
		const address = "participant.behavior.agent"
		heads, err := participantHistoryHeads(store.snapshot.Snapshot, address)
		if err != nil {
			t.Fatal(err)
		}
		command, err := ParticipantCommand(ParticipantCommandInput{Initialize: &runtimecontract.EpisodeInitializeRequest{ParticipantAddress: address}})
		if err != nil {
			t.Fatal(err)
		}
		injectFaults(owner, failure)
		_, err = owner.TransitionParticipant(t.Context(), startupIdentity("operator"), ParticipantTransition{
			ParticipantAddress: address, Command: command, ExpectedHistoryHeads: heads,
		})
		return err
	})
}

func TestLifecycleFailuresBoundHandoffEffects(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner, _, actor, _ := handoffEffectDispatchFixture(t)
		injectFaults(owner, failure)
		outcomes, err := owner.DispatchParticipantControlEffects(t.Context(), actor, actor.participant)
		if !failure.injected() && (len(outcomes) != 1 || outcomes[0].Disposition != controlEffectApplied) {
			t.Fatalf("healthy handoff did not apply exactly once: %v, %v", outcomes, err)
		}
		return err
	})
}

func TestLifecycleFailuresBoundViewEffects(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner, _, actor := viewEffectDispatchFixture(t)
		injectFaults(owner, failure)
		outcomes, err := owner.DispatchParticipantControlEffects(t.Context(), actor, viewEffectParticipant)
		if !failure.injected() && (len(outcomes) != 1 || outcomes[0].Disposition != controlEffectApplied) {
			t.Fatalf("healthy view did not apply exactly once: %v, %v", outcomes, err)
		}
		return err
	})
}

func TestLifecycleFailuresBoundClockTransitions(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner, store := emptyOwner(t)
		request := TimeRequest{Action: PauseTime, Clock: "time.clock.logical"}
		owner.target.components.Time = &clockTransitionFixture{want: request, lifecycle: statePaused}
		installReferenceTimeState(t, &store.snapshot.Snapshot)
		injectFaults(owner, failure)
		result, err := owner.ApplyTime(t.Context(), startupIdentity("operator"), request)
		if !failure.injected() && !result.Success {
			t.Fatalf("healthy clock did not pause: %v", err)
		}
		return err
	})
}

func TestLifecycleFailuresBoundControlContinuation(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner, store := emptyOwner(t)
		const participant = "participants.student"
		actor := policyTestIdentity{startupIdentity("teacher"), participant, "teacher"}
		installContinuationSource(t, owner, store, actor, true)
		injectFaults(owner, failure)
		_, err := owner.DispatchParticipantControlEffects(t.Context(), actor, participant)
		return err
	})
}

func TestLifecycleFailuresBoundGovernedControlEvaluation(t *testing.T) {
	sweepLifecycleFailures(t, func(t *testing.T, failure *faultPlan) error {
		t.Helper()
		owner := governedProductionTestOwner(t)
		identity, request, policy, _ := prepareGovernedTestAction(t, owner, "", nil)
		owner.crossing = &disjointCrossingPolicy{governedTestPolicy: policy}
		resolver := installLiveAdviceFixture(t, owner, liveAdviceOptions{retainMonitorResult: true})
		close(resolver.release)
		injectFaults(owner, failure)
		_, err := owner.Submit(t.Context(), identity, request)
		return err
	})
}
