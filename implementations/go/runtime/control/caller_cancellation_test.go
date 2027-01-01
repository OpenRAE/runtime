package control

import (
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
)

type cancellationCheckpoint struct {
	context.Context //nolint:containedctx // This context implementation delegates Done and cancellation to its parent.

	mu              sync.Mutex
	calls, cancelAt int
	cancel          context.CancelFunc
}

func (c *cancellationCheckpoint) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.cancelAt > 0 && c.calls >= c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

func (c *cancellationCheckpoint) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func sweepCallerCancellation(t *testing.T, call func(*testing.T, context.Context) error) {
	t.Helper()
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	baseline := &cancellationCheckpoint{Context: parent, cancel: cancel}
	if err := call(t, baseline); err != nil {
		t.Fatalf("healthy request returned %v", err)
	}
	count := baseline.count()
	if count == 0 {
		t.Fatal("request did not check its caller context")
	}
	stride := max(1, count/64)
	for at := 1; at <= count; at += stride {
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &cancellationCheckpoint{Context: parent, cancel: cancel, cancelAt: at}
			err := call(t, ctx)
			if parent.Err() == nil && err != nil {
				t.Fatalf("uncanceled request returned %v", err)
			}
			requireRuntimeBoundary(t, at, err)
		})
	}
}

func TestPlannerRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	for _, phase := range []PlanPhase{Provisioning, Orchestration, Evaluation} {
		t.Run(string(phase), func(t *testing.T) {
			sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
				t.Helper()
				owner, _, plan := plannerRuntimeSource(t, workflowTestSource) //nolint:contextcheck // Fixture startup and cleanup use t.Context; the request below uses the deliberately canceled context.
				registered, err := owner.RegisterPlannerProducedPlan(ctx, plan)
				if err != nil {
					return err
				}
				command, err := PlanCommand(registered, phase, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = owner.Submit(ctx, startupIdentity("operator"), Request{Command: command, IdempotencyKey: "caller-cancellation"})
				return err
			})
		})
	}
}

func TestRunRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, _, plan := plannerRuntimeSource(t, workflowTestSource) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only requests use the deliberately canceled context.
		actor := startupIdentity("operator")
		run, err := owner.Run(ctx, actor, owner.scope)
		if err != nil {
			return err
		}
		for range 10 {
			progress, err := run.AdvancePlan(ctx, actor, plan, "caller-cancellation")
			if err != nil || progress.State == stateSucceeded {
				return err
			}
		}
		return nil
	})
}

func TestParticipantRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, store := emptyOwner(t) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only requests use the deliberately canceled context.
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
		_, err = owner.TransitionParticipant(ctx, startupIdentity("operator"), ParticipantTransition{
			ParticipantAddress: address, Command: command, ExpectedHistoryHeads: heads,
		})
		return err
	})
}

func TestHandoffRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, _, actor, _ := handoffEffectDispatchFixture(t) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only requests use the deliberately canceled context.
		_, err := owner.DispatchParticipantControlEffects(ctx, actor, actor.participant)
		return err
	})
}

func TestViewRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, _, actor := viewEffectDispatchFixture(t) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only requests use the deliberately canceled context.
		_, err := owner.DispatchParticipantControlEffects(ctx, actor, viewEffectParticipant)
		return err
	})
}

func TestSchedulingRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, store, _ := initializedSchedulingOwner(t) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only requests use the deliberately canceled context.
		fixture := schedulingReferenceFixture(t, owner)
		owner.target.components.Participant = fixture
		store.snapshot.Snapshot = fixture.reference.Before
		owner.store = &schedulingCheckpointStore{startupStore: store}
		_, err := owner.ApplyScheduling(ctx, startupIdentity("operator"), SchedulingRequest{Action: "run-due", IdempotencyKey: "caller-cancellation"})
		return err
	})
}

func TestDeliveryRequestsPreserveCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, _, actor, application, _ := participantScheduledDelivery(t) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only requests use the deliberately canceled context.
		receipt, err := owner.DeliverParticipantInject(ctx, actor, application)
		if err != nil {
			return err
		}
		id, _ := receipt.OperationId.Value()
		_, err = owner.InjectDelivery(ctx, actor, id)
		return err
	})
}

func TestControlContinuationPreservesCancellationAtCooperativeBoundaries(t *testing.T) {
	sweepCallerCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		owner, store := emptyOwner(t) //nolint:contextcheck // Fixture startup and cleanup use t.Context; only the request is deliberately canceled.
		const participant = "participants.student"
		actor := policyTestIdentity{startupIdentity("teacher"), participant, "teacher"}
		installContinuationSource(t, owner, store, actor, true)
		_, err := owner.DispatchParticipantControlEffects(ctx, actor, participant)
		return err
	})
}
