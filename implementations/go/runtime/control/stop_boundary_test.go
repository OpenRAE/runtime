package control

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/clock"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

var errDisconnected = errors.New("the boundary has no connection to the owner")

// processLease holds the operating system process that one grant permits.
type processLease struct {
	closed  bool
	process *exec.Cmd
	done    chan struct{}
}

// processBoundary runs each workload as a process and ends it without its cooperation.
// Its deadline timer does not use the owner.
type processBoundary struct {
	testSupervisor

	clock        clock.Clock
	work         sync.Mutex
	disconnected bool
	leases       map[string]*processLease
	retained     map[string]bool
}

func newProcessBoundary() *processBoundary {
	return &processBoundary{boundaries: []string{"process"}, leases: map[string]*processLease{}, retained: map[string]bool{}}
}

func (b *processBoundary) AuthorizeEffect(ctx context.Context, grant execution.EffectGrant) error {
	if err := b.testSupervisor.AuthorizeEffect(ctx, grant); err != nil {
		return err
	}
	b.work.Lock()
	defer b.work.Unlock()
	if slices.ContainsFunc(append(slices.Clone(grant.Ancestors), grant.Binding.ExecutionID), func(id string) bool { return b.retained[id] }) {
		return errSupervisor
	}
	lease := &processLease{done: make(chan struct{})}
	b.leases[grant.GrantID] = lease
	time.AfterFunc(time.Until(grant.Deadline), func() {
		b.work.Lock()
		defer b.work.Unlock()
		_ = lease.isolate()
	})
	return nil
}

// isolate refuses a later start and kills the process. The caller holds the lock.
func (l *processLease) isolate() error {
	l.closed = true
	if l.process == nil {
		return nil
	}
	if err := l.process.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func (b *processBoundary) isolateAll() error {
	b.work.Lock()
	defer b.work.Unlock()
	if b.disconnected {
		return errDisconnected
	}
	var failures []error
	for _, lease := range b.leases {
		failures = append(failures, lease.isolate())
	}
	return errors.Join(failures...)
}

func (b *processBoundary) Contain(ctx context.Context, command execution.StopCommand) error {
	b.work.Lock()
	if !b.disconnected {
		b.retained[command.Binding.ExecutionID] = true
	}
	b.work.Unlock()
	return errors.Join(b.testSupervisor.Contain(ctx, command), b.isolateAll())
}

func (b *processBoundary) Stop(ctx context.Context, command execution.StopCommand) error {
	return errors.Join(b.testSupervisor.Stop(ctx, command), b.isolateAll())
}

func (b *processBoundary) ObserveStop(_ context.Context, command execution.StopCommand) (execution.StopObservation, error) {
	b.work.Lock()
	defer b.work.Unlock()
	if b.disconnected {
		return execution.StopObservation{}, errDisconnected
	}
	b.sequence++
	now := clock.Read(b.clock)
	return execution.StopObservation{
		Command: command, Sequence: b.sequence, ObservedAt: now, ExpiresAt: now.Add(10 * time.Second), Stopped: b.running() == 0,
	}, nil
}

// running counts the live processes. The caller holds the lock.
func (b *processBoundary) running() int {
	count := 0
	for _, lease := range b.leases {
		if lease.process == nil {
			continue
		}
		select {
		case <-lease.done:
		default:
			count++
		}
	}
	return count
}

func (b *processBoundary) live() int {
	b.work.Lock()
	defer b.work.Unlock()
	return b.running()
}

func (b *processBoundary) connect(connected bool) {
	b.work.Lock()
	defer b.work.Unlock()
	b.disconnected = !connected
}

// start runs a process that ends only when the boundary kills it or the test program ends.
func (b *processBoundary) start(ctx context.Context) (*processLease, error) {
	b.work.Lock()
	defer b.work.Unlock()
	lease := b.leases[execution.EffectGrants(ctx)[0].GrantID]
	if lease == nil || lease.closed || lease.process != nil {
		return nil, errSupervisor
	}
	// The process does not end with the call of the owner.
	command := exec.CommandContext(context.WithoutCancel(ctx), "cat")
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err = command.Start(); err != nil {
		return nil, errors.Join(err, input.Close())
	}
	lease.process = command
	go func(open io.Closer) {
		_ = command.Wait()
		_ = open.Close()
		close(lease.done)
	}(input)
	return lease, nil
}

// boundaryRun holds a parent and a delegated child that run as processes.
type boundaryRun struct {
	owner    *runtimeOwner
	boundary *processBoundary
	contexts []context.Context
	active   sync.WaitGroup
	states   [2]string
}

func startBoundaryRun(t *testing.T, budget time.Duration) *boundaryRun {
	t.Helper()
	limits := stopSupervision()
	limits.Execution, limits.Admission, limits.Observation, limits.Commit, limits.Drain = budget, time.Minute, time.Minute, time.Minute, time.Minute
	run := &boundaryRun{boundary: newProcessBoundary()}
	owner, err := newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{
		Store: store.NewMemory(), Authority: startupAuthority{}, Supervision: limits,
	}, run.boundary)
	if err != nil {
		t.Fatal(err)
	}
	run.owner = owner
	t.Cleanup(func() { closeStopOwner(t, owner) })
	entered := make(chan context.Context, 2)
	work := func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		lease, startErr := run.boundary.start(ctx)
		entered <- ctx
		if startErr != nil {
			return runtimecontract.ApplyResult{}, startErr
		}
		<-lease.done
		return runtimecontract.ApplyResult{Success: false, Snapshot: snapshot}, nil
	}
	run.active.Go(func() { run.states[0], _, _ = submitStopEffect(t, owner, "parent", work) })
	run.contexts = append(run.contexts, <-entered)
	parent := execution.EffectGrants(run.contexts[0])[0].Binding.ExecutionID
	run.active.Go(func() { run.states[1], _ = runStopChild(t, owner, parent, "child", work) })
	run.contexts = append(run.contexts, <-entered)
	if live := run.boundary.live(); live != 2 {
		t.Fatalf("live processes = %d, want a parent and a child", live)
	}
	return run
}

func (r *boundaryRun) expectEnded(t *testing.T, request StopRequest) {
	t.Helper()
	r.active.Wait()
	if live := r.boundary.live(); live != 0 {
		t.Errorf("live processes = %d", live)
	}
	for _, state := range r.states {
		if state == stateSucceeded {
			t.Error("isolated work was reported as successful")
		}
	}
	for _, ctx := range r.contexts {
		if _, err := r.boundary.start(ctx); err == nil {
			t.Error("a delayed start used a closed grant")
		}
	}
	expectStopStatus(t, r.owner, request, StopStopped)
}

func TestStopProcess(t *testing.T) {
	run := startBoundaryRun(t, 5*time.Minute)
	request := stopRequest(run.owner.scope, "stop-1", 1)
	mustStop(t, run.owner, request)
	run.expectEnded(t, request)
	if deadline := execution.EffectGrants(run.contexts[0])[0].Deadline; !clock.Read(run.owner.clock).Before(deadline) {
		t.Error("the work ended at the deadline and not at the stop")
	}
}

func TestStopExpiryProcess(t *testing.T) {
	run := startBoundaryRun(t, 5*time.Second)
	run.boundary.connect(false)
	request := stopRequest(run.owner.scope, "stop-1", 1)
	mustStop(t, run.owner, request)
	expectStopStatus(t, run.owner, request, StopMissing)
	// The owner cannot reach the boundary. Only the deadline ends the work.
	for _, ctx := range run.contexts {
		grant := execution.EffectGrants(ctx)[0]
		run.boundary.work.Lock()
		done := run.boundary.leases[grant.GrantID].done
		run.boundary.work.Unlock()
		select {
		case <-done:
		case <-time.After(time.Until(grant.Deadline) + 30*time.Second):
			t.Fatal("disconnected work continued after its deadline")
		}
		if clock.Read(run.owner.clock).Before(grant.Deadline) {
			t.Error("disconnected work ended before its deadline")
		}
	}
	expectStopStatus(t, run.owner, request, StopMissing)
	run.boundary.connect(true)
	run.expectEnded(t, request)
}

func openStopFile(t *testing.T, path string, supervisor execution.Supervisor) (*runtimeOwner, error) {
	t.Helper()
	ledger, err := store.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := ledger.Acquire(t.Context(), "target:stub")
	if err != nil {
		t.Fatal(err)
	}
	limits := stopSupervision()
	limits.Admission, limits.Commit = time.Minute, time.Minute
	return newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{
		Profile: profile.P1, Store: ledger, Lease: lease, Authority: startupAuthority{}, Clock: testStartupClock, Supervision: limits,
	}, supervisor)
}

// A copy from before the last owner has the epoch of that owner. The supervisor must refuse the copy.
func TestStopReplacedLedger(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil { //nolint:gosec // The ledger needs a private directory, which needs the search permission.
		t.Fatal(err)
	}
	live, image, replaced := filepath.Join(root, "live"), filepath.Join(root, "image.sqlite3"), filepath.Join(root, "replaced")
	maintain := func(args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if status := store.RunMaintenance(t.Context(), append(args, "--target", "stub", "--run-scope", "run:default"), &stdout, &stderr); status != 0 {
			t.Fatalf("maintenance %v = %d, %s", args, status, stderr.String())
		}
	}
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	first, err := openStopFile(t, live, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	mustStop(t, first, stopRequest(first.scope, "stop-1", 1))
	closeStopOwner(t, first)
	maintain("backup", live, image)
	second, err := openStopFile(t, live, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	closeStopOwner(t, second)
	// The new location has no earlier ledger, so the restore command cannot compare the two.
	maintain("restore", image, replaced)
	if owner, openErr := openStopFile(t, replaced, supervisor); openErr == nil {
		closeStopOwner(t, owner)
		t.Error("an owner reused the epoch of a later owner")
	}
	third, err := openStopFile(t, live, supervisor)
	if err != nil {
		t.Fatalf("the current ledger did not open: %v", err)
	}
	closeStopOwner(t, third)
}
