package conformance

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	"github.com/OpenRAE/rae/implementations/go/base/fault"
	portable "github.com/OpenRAE/rae/implementations/go/conformance"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
)

// checkCancellation cancels permanently at a selected cooperative check.
// Done and Err belong to the same standard cancel context.
type checkCancellation struct {
	context.Context //nolint:containedctx // This context implementation delegates Done and cancellation to its parent.

	mu              sync.Mutex
	calls, cancelAt int
	cancel          context.CancelFunc
}

func (c *checkCancellation) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.cancelAt > 0 && c.calls >= c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

func (c *checkCancellation) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func checkProbeCancellation(t *testing.T, run func(*testing.T, context.Context) error) {
	t.Helper()
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	baseline := &checkCancellation{Context: parent, cancel: cancel}
	if err := run(t, baseline); err != nil {
		t.Fatalf("healthy probe returned %v", err)
	}
	count := baseline.count()
	if count == 0 {
		t.Fatal("probe did not check its caller context")
	}
	const observations = 64
	stride := max(1, count/observations)
	for at := 1; at <= count; at += stride {
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &checkCancellation{Context: parent, cancel: cancel, cancelAt: at}
			err := run(t, ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				if _, classified := fault.CategoryOf(err); !classified || parent.Err() == nil {
					t.Fatalf("canceled probe returned an unrelated failure: %v", err)
				}
			}
		})
	}
}

func TestTargetProbePreservesCancellationAtCooperativeBoundaries(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		target, options := targetFixture(t, stub.Options{WithOrchestrator: true, WithEvaluator: true})
		// Cancellation assertions do not depend on cold admission or cleanup speed.
		budget := control.DefaultSupervision()
		budget.Admission, budget.Observation = 15*time.Second, 15*time.Second
		budget.Commit, budget.Drain = 15*time.Second, 15*time.Second
		options.Runtime.Supervision = budget
		_, err := runner.CheckTarget(ctx, target, options)
		return err
	})
}

func TestMixedProbePreservesCancellationAtCooperativeBoundaries(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		harness := &liveMixedHarness{test: t}
		_, err := runner.CheckMixed(ctx, harness, []string{"edge-executes"})
		return err
	})
}

func TestModularProbePreservesCancellationAcrossReopen(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		target, probe := boundaryModularCase(t)
		_, err := runner.CheckModular(ctx, target, boundaryModularHarness{probe}, ModularSelection{Obligations: []string{"duplicate"}, StoreRoot: t.TempDir()})
		return err
	})
}

func TestOpacityProbePreservesCancellationAcrossObservation(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		target, harness := opacityLiveFixture(t)
		_, err := runner.opacityCases(ctx, target, harness, portable.HermeticLive)
		return err
	})
}

func TestHandoffProbePreservesCancellationAcrossTransfer(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		harness := &liveMixedHarness{test: t}
		_, err := runner.CheckMixed(ctx, harness, []string{"handoff-commits"})
		return err
	})
}

func TestReusableControlProbePreservesCancellationAcrossCycles(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		_, err := runner.CheckMixed(ctx, &liveMixedHarness{test: t}, []string{mixedControlRepeatedCycles})
		return err
	})
}

func TestPolicyProbePreservesCancellationAtReadbackBoundaries(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCancellation(t, func(t *testing.T, ctx context.Context) error {
		t.Helper()
		target, probe := participantLiveFixture(t, "permit")
		_, err := runner.policyCases(ctx, target, profileFullControlPlane, partialPolicyHarness{probe: probe})
		return err
	})
}
