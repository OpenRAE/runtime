package providertest

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const mountedRun = "run:mounted"

func stopTime(seconds int) time.Time { return time.Date(2026, 1, 1, 0, 0, seconds, 0, time.UTC) }

const nativeBoundary, detachedBoundary, otherName = "native", "detached", "other"

func effectAdmission(epoch int64, id, runScope, boundary string, ancestors ...string) provider.EffectAdmission {
	bound := execution.Binding{Target: target, Run: runScope, RootID: run, ParentID: ancestors[len(ancestors)-1], ExecutionID: id, Epoch: epoch}
	return provider.EffectAdmission{Boundaries: []string{boundary},
		Grant: execution.EffectGrant{Binding: bound, Ancestors: ancestors, GrantID: "grant:" + id, RequestDigest: bindingDigest, Deadline: stopTime(30)}}
}

func stopAdmission(id, runScope, stop string, revision int64, ancestors ...string) provider.StopAdmission {
	bound := execution.Binding{Target: target, Run: runScope, RootID: run, ExecutionID: id}
	if len(ancestors) > 0 {
		bound.ParentID = ancestors[len(ancestors)-1]
	}
	return provider.StopAdmission{Ancestors: ancestors,
		Record: provider.StopRecord{Command: execution.StopCommand{Binding: bound, StopID: stop, Revision: revision, Cause: execution.EmergencyStop},
			ActorID: actor, Scopes: []string{"role:operator"}, RecordedAt: stopTime(1)},
		Audit: provider.AuditEvent{Timestamp: timestamp, Action: "emergency_stop", Identity: actor, Target: target, Allowed: true, Details: map[string]any{countDetail: int64(1)}}}
}

// stopJournal gives the optional stop interface at a new owner epoch.
//
//nolint:ireturn // The contract test uses the public provider interface.
func stopJournal(t *testing.T, store provider.AtomicStore) (provider.StopStore, int64, bool) {
	t.Helper()
	journal, supported := store.(provider.StopStore)
	if !supported {
		return nil, 0, false
	}
	epoch, err := store.AdmitExecutionGeneration(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return journal, epoch, true
}

func testStopOrder(t *testing.T, store provider.AtomicStore) {
	t.Helper()
	journal, epoch, supported := stopJournal(t, store)
	if !supported {
		return
	}
	ctx := t.Context()
	first, err := journal.GrantEffect(ctx, effectAdmission(epoch, operation, mountedRun, nativeBoundary, run, mountedRun))
	if err != nil || first.Attempt != 1 || first.Binding.JournalID == "" || first.Binding.Position < 1 {
		t.Fatalf("first grant = %+v, %v", first, err)
	}
	again, err := journal.GrantEffect(ctx, effectAdmission(epoch, operation, mountedRun, detachedBoundary, run, mountedRun))
	if err != nil || again.Attempt != 2 || again.Binding.Position <= first.Binding.Position || again.Binding.JournalID != first.Binding.JournalID {
		t.Fatalf("second attempt = %+v, %v", again, err)
	}
	checkRefusedGrants(t, journal, []provider.EffectAdmission{
		effectAdmission(epoch, operation, run, nativeBoundary, run),
		effectAdmission(epoch-1, operation, mountedRun, nativeBoundary, run, mountedRun),
		effectAdmission(epoch, otherOperation, mountedRun, nativeBoundary, "run:foreign", mountedRun),
		effectAdmission(epoch, otherOperation, mountedRun, "", run, mountedRun),
	})
	stopped, err := journal.CommitStop(ctx, stopAdmission(mountedRun, mountedRun, "stop-1", 1, run))
	if err != nil || stopped.Command.Binding.Position <= again.Binding.Position || stopped.Command.Cause != execution.EmergencyStop {
		t.Fatalf("stop = %+v, %v", stopped, err)
	}
	for _, id := range []string{operation, otherOperation} {
		if _, err = journal.GrantEffect(ctx, effectAdmission(epoch, id, mountedRun, nativeBoundary, run, mountedRun)); !execution.IsEmergencyStop(err) {
			t.Errorf("grant below the stop = %v", err)
		}
	}
	if _, err = journal.GrantEffect(ctx, effectAdmission(epoch, "unrelated", run, nativeBoundary, run)); err != nil {
		t.Errorf("unrelated grant = %v", err)
	}
	checkStopRetry(t, store, journal, stopped)
	view, err := journal.LoadStop(ctx, mountedRun)
	if err != nil || !view.Protected || !slices.Equal(view.Boundaries, []string{detachedBoundary, nativeBoundary}) || view.Stop == nil || !slices.Equal(view.Ancestors, []string{run}) {
		t.Fatalf("stop view = %+v, %v", view, err)
	}
	absent, err := journal.LoadStop(ctx, "absent")
	if err != nil || absent.Execution != (execution.Binding{}) || absent.JournalID != view.JournalID {
		t.Fatalf("absent view = %+v, %v", absent, err)
	}
}

func checkRefusedGrants(t *testing.T, journal provider.StopStore, refused []provider.EffectAdmission) {
	t.Helper()
	for i, admission := range refused {
		if _, err := journal.GrantEffect(t.Context(), admission); err == nil || execution.IsEmergencyStop(err) {
			t.Errorf("refused grant %d = %v", i, err)
		}
	}
}

func checkStopRetry(t *testing.T, store provider.AtomicStore, journal provider.StopStore, stopped provider.StopRecord) {
	t.Helper()
	ctx := t.Context()
	retry, err := journal.CommitStop(ctx, stopAdmission(mountedRun, mountedRun, "stop-1", 1, run))
	if err != nil || retry.Command != stopped.Command || !retry.RecordedAt.Equal(stopped.RecordedAt) {
		t.Fatalf("stop retry = %+v, %v", retry, err)
	}
	foreign := stopAdmission(mountedRun, mountedRun, "stop-1", 1, run)
	foreign.Record.ActorID = otherName
	conflicts := []provider.StopAdmission{
		foreign,
		stopAdmission(mountedRun, mountedRun, "stop-1", 2, run),
		stopAdmission(mountedRun, mountedRun, "stop-2", 1, run),
		stopAdmission(mountedRun, mountedRun, "stop-2", 0, run),
	}
	for i, admission := range conflicts {
		if _, err = journal.CommitStop(ctx, admission); !errors.Is(err, provider.ErrConflict) {
			t.Errorf("conflicting stop %d = %v", i, err)
		}
	}
	events, err := store.ReadAudit(ctx)
	if err != nil || len(events) != 1 || events[0].Action != "emergency_stop" {
		t.Errorf("stop audit = %+v, %v", events, err)
	}
	if found, err := journal.ExecutionStopped(ctx, []string{run, mountedRun}); err != nil || !found {
		t.Errorf("stopped path = %v, %v", found, err)
	}
	if found, err := journal.ExecutionStopped(ctx, []string{run, "unrelated"}); err != nil || found {
		t.Errorf("unrelated path = %v, %v", found, err)
	}
	if records, err := journal.LoadStopRecords(ctx); err != nil || len(records) != 1 || records[0].Command != stopped.Command {
		t.Errorf("stop records = %+v, %v", records, err)
	}
}

func testStopEvidence(t *testing.T, store provider.AtomicStore) {
	t.Helper()
	journal, epoch, supported := stopJournal(t, store)
	if !supported {
		return
	}
	ctx := t.Context()
	if _, err := journal.GrantEffect(ctx, effectAdmission(epoch, operation, run, nativeBoundary, run)); err != nil {
		t.Fatal(err)
	}
	stopped, err := journal.CommitStop(ctx, stopAdmission(run, run, "stop-1", 1))
	if err != nil {
		t.Fatal(err)
	}
	command := stopped.Command
	command.Boundary = nativeBoundary
	valid := execution.StopObservation{Command: command, Sequence: 4, ObservedAt: stopTime(2), ExpiresAt: stopTime(3), Stopped: true}
	if err = journal.CommitStopEvidence(ctx, valid); err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*execution.StopObservation){
		"repeated sequence": func(*execution.StopObservation) {},
		"lower sequence":    func(o *execution.StopObservation) { o.Sequence = 3 },
		"wrong execution":   func(o *execution.StopObservation) { o.Command.Binding.ExecutionID = operation },
		"wrong stop":        func(o *execution.StopObservation) { o.Command.StopID = "stop-2" },
		"wrong revision":    func(o *execution.StopObservation) { o.Command.Revision = 2 },
		"old epoch":         func(o *execution.StopObservation) { o.Command.Binding.Epoch-- },
		"wrong journal":     func(o *execution.StopObservation) { o.Command.Binding.JournalID = otherName },
		"wrong position":    func(o *execution.StopObservation) { o.Command.Binding.Position++ },
		"wrong boundary":    func(o *execution.StopObservation) { o.Command.Boundary = otherName },
	}
	for name, change := range changes {
		observation := valid
		if name != "repeated sequence" {
			observation.Sequence = 5
		}
		change(&observation)
		if err = journal.CommitStopEvidence(ctx, observation); !errors.Is(err, provider.ErrConflict) {
			t.Errorf("%s = %v, want conflict", name, err)
		}
	}
	checkStopReplacement(t, store, journal, valid)
}

func checkStopReplacement(t *testing.T, store provider.AtomicStore, journal provider.StopStore, valid execution.StopObservation) {
	t.Helper()
	ctx := t.Context()
	epoch, err := store.AdmitExecutionGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next := valid
	next.Sequence = 9
	if err = journal.CommitStopEvidence(ctx, next); !errors.Is(err, provider.ErrConflict) {
		t.Errorf("evidence of the replaced owner = %v", err)
	}
	next.Command.Binding.Epoch, next.Sequence = epoch, 1
	if err = journal.CommitStopEvidence(ctx, next); err != nil {
		t.Errorf("evidence of the new owner = %v", err)
	}
	widened := stopAdmission(run, run, "stop-1", 1)
	widened.Boundaries = []string{detachedBoundary}
	if _, err = journal.CommitStop(ctx, widened); err != nil {
		t.Fatal(err)
	}
	view, err := journal.LoadStop(ctx, run)
	if err != nil || len(view.Evidence) != 1 || view.Evidence[0].Sequence != 1 || !slices.Equal(view.Boundaries, []string{detachedBoundary, nativeBoundary}) {
		t.Fatalf("widened view = %+v, %v", view, err)
	}
	if _, err = journal.CommitStop(ctx, stopAdmission(run, run, "stop-2", 2)); err != nil {
		t.Fatal(err)
	}
	if view, err = journal.LoadStop(ctx, run); err != nil || len(view.Evidence) != 0 || view.Stop.Command.Revision != 2 {
		t.Fatalf("new revision kept old evidence: %+v, %v", view, err)
	}
}
