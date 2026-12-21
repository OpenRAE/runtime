package experiment

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
)

type journalCallFailure struct {
	mu        sync.Mutex
	calls, at int
	hit       bool
}

func (f *journalCallFailure) fail() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.at == f.calls {
		f.hit = true
		return errors.New("synthetic journal private detail")
	}
	return nil
}

type sequenceFailureJournal struct {
	AtomicJournal

	failure *journalCallFailure
}

func (j *sequenceFailureJournal) Load(ctx context.Context) ([]Decision, error) {
	if err := j.failure.fail(); err != nil {
		return nil, err
	}
	return j.AtomicJournal.Load(ctx)
}
func (j *sequenceFailureJournal) Claim(ctx context.Context, d Decision) (bool, error) {
	if err := j.failure.fail(); err != nil {
		return false, err
	}
	return j.AtomicJournal.Claim(ctx, d)
}
func (j *sequenceFailureJournal) ClaimBatch(ctx context.Context, decisions []Decision, expected []string) error {
	if err := j.failure.fail(); err != nil {
		return err
	}
	return j.AtomicJournal.ClaimBatch(ctx, decisions, expected)
}

func sweepExperimentJournal(t *testing.T, run func(*testing.T, *coordinator, *journalCallFailure) error) {
	t.Helper()
	template := runtimeCoordinator(t, newRuntime(t, &testHost{}, &testJournal{})).options
	evidence := fixtureEvidence(t)
	t.Run("healthy", func(t *testing.T) { checkExperimentJournalFailure(t, template, evidence, 0, run) })
	if t.Failed() {
		return
	}
	for at := 1; at <= 200; at++ {
		hit := false
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			hit = checkExperimentJournalFailure(t, template, evidence, at, run)
		})
		if !hit {
			return
		}
	}
	t.Fatal("journal sequence exceeded its bounded test budget")
}

func TestJournalSequenceFailuresPreserveCoordinatorProgress(t *testing.T) {
	sweepExperimentJournal(t, func(t *testing.T, c *coordinator, _ *journalCallFailure) error {
		t.Helper()
		host, ok := c.options.Host.(terminalHost)
		if !ok {
			t.Fatal("fixture did not supply the terminal host")
		}
		host.ceased = false
		if _, err := c.Records(t.Context(), c.options.Identity, RecordOptions{}); err != nil {
			return fmt.Errorf("records: %w", err)
		}
		for index := range 4 {
			if _, err := c.Advance(t.Context(), c.options.Identity); err != nil {
				return fmt.Errorf("advance %d: %w", index, err)
			}
		}
		return c.Cancel(t.Context(), c.options.Identity)
	})
}

func TestJournalSequenceFailuresPreserveAssignedWorkerProgress(t *testing.T) {
	sweepExperimentJournal(t, func(t *testing.T, c *coordinator, failure *journalCallFailure) error {
		t.Helper()
		return runAssignedJournalSequence(t, c, failure)
	})
}

func checkExperimentJournalFailure(t *testing.T, template Options, evidence map[string]any, at int, run func(*testing.T, *coordinator, *journalCallFailure) error) bool {
	t.Helper()
	failure := &journalCallFailure{at: at}
	options := template
	options.TargetScope = "target:stub"
	options.Host = terminalHost{testHost: &testHost{ceased: true}, evidence: evidence}
	options.Journal = &sequenceFailureJournal{AtomicJournal: atomicTestJournal{&testJournal{}}, failure: failure}
	coordinator, err := New(t.Context(), options)
	if err == nil {
		c := runtimeCoordinator(t, coordinator)
		t.Cleanup(func() {
			for _, deadline := range c.deadlines {
				deadline.timer.Stop()
			}
		})
		err = run(t, c, failure)
	}
	hit := failure.hit
	if !hit && err != nil {
		t.Fatalf("healthy journal sequence failed: %v", err)
	}
	if err != nil {
		if _, known := fault.CategoryOf(err); !known || strings.Contains(err.Error(), "private detail") {
			t.Fatal("journal outage escaped the runtime error boundary", err)
		}
	}
	return hit
}

func runAssignedJournalSequence(t *testing.T, c *coordinator, failure *journalCallFailure) error {
	t.Helper()
	assigned, err := c.Assign(t.Context(), c.options.Identity, c.slots[0].entry.PlanEntryID, "worker-a", 1)
	if err != nil {
		return err
	}
	options := c.options
	options.Identity = Identity{ActorID: "worker-a", AuthorizationScope: []string{"run"}}
	options.Journal = &sequenceFailureJournal{AtomicJournal: atomicTestJournal{&testJournal{}}, failure: failure}
	worker, err := BindAssigned(t.Context(), assigned, options)
	if err != nil {
		return err
	}
	for range 4 {
		if _, err = worker.Advance(t.Context(), options.Identity, nil); err != nil {
			return err
		}
	}
	if _, err = worker.Outcome(t.Context(), options.Identity); err != nil {
		return err
	}
	if err = c.Cancel(t.Context(), c.options.Identity); err != nil {
		return err
	}
	view, err := transportView(assigned)
	if err != nil {
		return err
	}
	control, err := c.AssignmentControl(t.Context(), c.options.Identity, assignmentDigest(view))
	if err != nil {
		return err
	}
	_, err = worker.Advance(t.Context(), options.Identity, &control)
	return err
}
