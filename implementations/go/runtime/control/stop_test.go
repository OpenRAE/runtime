package control

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

const stopOperator = startupIdentity("operator")

func mustStop(t *testing.T, owner *runtimeOwner, request StopRequest) StopReceipt {
	t.Helper()
	receipt, err := EmergencyStop(t.Context(), owner, stopOperator, request)
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func expectStopStatus(t *testing.T, owner *runtimeOwner, request StopRequest, want StopStatus) {
	t.Helper()
	if got, err := EmergencyStatus(t.Context(), owner, stopOperator, request); err != nil || got != want {
		t.Errorf("status = %q, %v, want %q", got, err, want)
	}
}

type refusedAction string

func (a refusedAction) Authorize(_ context.Context, _ Identity, action, _ string) error {
	if action == string(a) {
		return errSupervisor
	}
	return nil
}

func TestStopScope(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, ledger := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	foreign := admissionBoundaryIdentity{startupIdentity: "operator", scopes: []string{"role:viewer"}}
	valid := stopRequest(owner.scope, "stop-1", 1)
	refused := []struct {
		name     string
		identity Identity
		request  StopRequest
		category fault.Category
	}{
		{"missing identity", nil, valid, fault.Authorization},
		{"missing operator scope", foreign, valid, fault.Authorization},
		{"unknown execution", stopOperator, stopRequest("run:unknown", "stop-1", 1), fault.NotFound},
		{"missing execution", stopOperator, stopRequest("", "stop-1", 1), fault.InvalidInput},
		{"missing stop ID", stopOperator, stopRequest(owner.scope, "", 1), fault.InvalidInput},
		{"revision zero", stopOperator, stopRequest(owner.scope, "stop-1", 0), fault.InvalidInput},
	}
	for _, c := range refused {
		_, err := EmergencyStop(t.Context(), owner, c.identity, c.request)
		if category, _ := fault.CategoryOf(err); err == nil || category != c.category {
			t.Errorf("%s = %v", c.name, err)
		}
	}
	if _, err := EmergencyStop(t.Context(), nil, stopOperator, valid); err == nil {
		t.Error("a stop without a plane was accepted")
	}
	owner.authority = refusedAction(emergencyStopAction)
	if _, err := EmergencyStop(t.Context(), owner, stopOperator, valid); err == nil {
		t.Error("the authority did not control the stop")
	}
	if records, err := owner.directory.stops.store.LoadStopRecords(t.Context()); err != nil || len(records) != 0 {
		t.Errorf("a refused stop left records: %v, %v", records, err)
	}
	owner.authority = startupAuthority{}
	mustStop(t, owner, valid)
	owner.authority = refusedAction(emergencyStatusAction)
	if _, err := EmergencyStatus(t.Context(), owner, stopOperator, valid); err == nil {
		t.Error("the authority did not control the status")
	}
	owner.authority = startupAuthority{}
	checkStopConflicts(t, owner, valid)
	events, err := ledger.ReadAudit(t.Context())
	if err != nil || len(events) != 1 || events[0].Action != emergencyStopAction || events[0].Identity != "operator" {
		t.Errorf("stop audit = %+v, %v", events, err)
	}
}

func checkStopConflicts(t *testing.T, owner *runtimeOwner, valid StopRequest) {
	t.Helper()
	for _, request := range []StopRequest{stopRequest(owner.scope, "stop-1", 2), stopRequest(owner.scope, "stop-2", 1)} {
		if _, err := EmergencyStop(t.Context(), owner, stopOperator, request); !errors.Is(err, provider.ErrConflict) {
			t.Errorf("conflicting stop = %v", err)
		}
		if _, err := EmergencyStatus(t.Context(), owner, stopOperator, request); !errors.Is(err, provider.ErrConflict) {
			t.Errorf("status of another stop = %v", err)
		}
	}
	if _, err := EmergencyStop(t.Context(), owner, startupIdentity("other"), valid); !errors.Is(err, provider.ErrConflict) {
		t.Errorf("a retry of another actor = %v", err)
	}
}

func TestStopMountedScope(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	root, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, root)
	children := map[string]*runtimeOwner{}
	for _, scope := range []string{"run:one", "run:two"} {
		child, err := root.openScopedRun(t.Context(), stopOperator, Options{RunScope: scope, Store: store.NewMemory()})
		if err != nil {
			t.Fatal(err)
		}
		children[scope] = child
	}
	one, two := children["run:one"], children["run:two"]
	for _, foreign := range []string{root.scope, "run:two"} {
		if _, err := EmergencyStop(t.Context(), one, stopOperator, stopRequest(foreign, "stop-1", 1)); err == nil {
			t.Errorf("a mounted plane stopped %s", foreign)
		}
	}
	receipt := mustStop(t, one, stopRequest("run:one", "stop-1", 1))
	if receipt.Run != "run:one" || receipt.RootID != root.scope || receipt.Target != "target:stub" || receipt.Cause != execution.EmergencyStop {
		t.Errorf("receipt = %+v", receipt)
	}
	if _, _, err := submitStopEffect(t, one, "one", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Errorf("work in the stopped run = %v", err)
	}
	if state, code, err := submitStopEffect(t, two, "two", unchangedEffect); err != nil || state != stateSucceeded {
		t.Errorf("work in the other run = %s, %s, %v", state, code, err)
	}
	if _, err := EmergencyStatus(t.Context(), two, stopOperator, stopRequest("run:one", "stop-1", 1)); err == nil {
		t.Error("a mounted plane read the stop of another run")
	}
	mustStop(t, root, stopRequest(root.scope, "stop-root", 1))
	if _, _, err := submitStopEffect(t, two, "two-again", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Errorf("work below the stopped root = %v", err)
	}
	expectStopStatus(t, root, stopRequest(root.scope, "stop-root", 1), StopStopped)
}

func TestStopRedaction(t *testing.T) {
	const secret = "secret-token"
	supervisor := &testSupervisor{boundaries: []string{"native"}, refuse: errSupervisor}
	owner, ledger := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	state, code, err := submitStopEffect(t, owner, "refused", unchangedEffect)
	if err != nil || state != stateCancelled || code != "runtime.control-plane.effect-grant-unavailable" {
		t.Fatalf("refused effect = %s, %s, %v", state, code, err)
	}
	supervisor.observe = func(execution.StopCommand, execution.StopObservation) (execution.StopObservation, error) {
		return execution.StopObservation{}, errSupervisor
	}
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	expectStopStatus(t, owner, request, StopMissing)
	events, err := ledger.ReadAudit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	records, err := ledger.LoadRecords(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	retained := []any{events}
	for _, record := range records {
		retained = append(retained, record.Status(), record.Receipt())
	}
	for _, value := range retained {
		if raw, digestErr := commitmentText(value); digestErr != nil || strings.Contains(raw, secret) {
			t.Errorf("retained output has foreign text or cannot be read: %v", digestErr)
		}
	}
	_, err = newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{Store: store.NewMemory(), Authority: startupAuthority{}, Clock: testStartupClock},
		&testSupervisor{verify: func(execution.Binding) error { return errSupervisor }})
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("journal refusal = %v", err)
	}
}

func TestStopRace(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	var mu sync.Mutex
	var positions []int64
	started := func(ctx context.Context) {
		mu.Lock()
		defer mu.Unlock()
		for _, grant := range execution.EffectGrants(ctx) {
			positions = append(positions, grant.Binding.Position)
		}
	}
	entered, release := make(chan string), make(chan struct{})
	block := func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		started(ctx)
		entered <- execution.EffectGrants(ctx)[0].Binding.ExecutionID
		<-release
		return unchangedEffect(ctx, snapshot)
	}
	var active sync.WaitGroup
	var parentState string
	var parentErr, childErr error
	active.Go(func() { parentState, _, parentErr = submitStopEffect(t, owner, "parent", block) })
	parent := <-entered
	active.Go(func() { _, childErr = runStopChild(t, owner, parent, "child", block) })
	<-entered

	begin := make(chan struct{})
	var racing sync.WaitGroup
	quick := func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		started(ctx)
		return unchangedEffect(ctx, snapshot)
	}
	for _, key := range []string{"new-1", "new-2", "retry", "retry", "new-3"} {
		racing.Go(func() {
			<-begin
			_, _ = runStopChild(t, owner, parent, key, quick)
		})
	}
	close(begin)
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	racing.Wait()
	view, err := owner.loadStop(t.Context(), owner.scope)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(positions) < 2 || slices.Max(positions) >= view.Stop.Command.Binding.Position {
		t.Errorf("effect positions %v reach the stop position %d", positions, view.Stop.Command.Binding.Position)
	}
	before := len(positions)
	mu.Unlock()
	for _, key := range []string{"late", "retry"} {
		if state, childFailure := runStopChild(t, owner, parent, key, quick); childFailure == nil && state != stateCancelled && key == "late" {
			t.Errorf("%s started after the stop: %s", key, state)
		}
	}
	mu.Lock()
	if len(positions) != before {
		t.Error("an effect started after the stop")
	}
	mu.Unlock()
	close(release)
	active.Wait()
	if parentErr != nil || childErr != nil || parentState != stateSucceeded {
		t.Errorf("completed effects were not kept: %s, %v, %v", parentState, parentErr, childErr)
	}
	if _, contained, stopped := supervisor.counts(); contained == 0 || stopped == 0 {
		t.Error("the active work was not contained")
	}
}

func TestStopOperation(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	entered, release := make(chan string), make(chan struct{})
	var active sync.WaitGroup
	active.Go(func() {
		_, _, _ = submitStopEffect(t, owner, "parent", func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
			entered <- execution.EffectGrants(ctx)[0].Binding.ExecutionID
			<-release
			return unchangedEffect(ctx, snapshot)
		})
	})
	parent := <-entered
	receipt := mustStop(t, owner, stopRequest(parent, "stop-1", 1))
	if receipt.Run != owner.scope || receipt.RootID != owner.scope {
		t.Errorf("receipt = %+v", receipt)
	}
	if _, err := runStopChild(t, owner, parent, "child", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Errorf("child of the stopped operation = %v", err)
	}
	close(release)
	active.Wait()
	if state, _, err := submitStopEffect(t, owner, "sibling", unchangedEffect); err != nil || state != stateSucceeded {
		t.Errorf("unrelated operation = %s, %v", state, err)
	}
}

func TestStopRecovery(t *testing.T) {
	ledger := newRetainedLedger(t)
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	first := openStopOwner(t, ledger, supervisor)
	request := stopRequest(first.scope, "stop-1", 1)
	if _, _, err := submitStopEffect(t, first, "before", unchangedEffect); err != nil {
		t.Fatal(err)
	}
	receipt := mustStop(t, first, request)
	expectStopStatus(t, first, request, StopStopped)
	closeStopOwner(t, first)

	_, contained, _ := supervisor.counts()
	var stale execution.StopCommand
	supervisor.observe = func(_ execution.StopCommand, observation execution.StopObservation) (execution.StopObservation, error) {
		observation.Command = stale
		return observation, nil
	}
	stale = supervisor.contained[contained-1]
	second := openStopOwner(t, ledger, supervisor)
	if _, after, _ := supervisor.counts(); after <= contained {
		t.Error("the new owner did not send the retained stop")
	}
	latest := supervisor.contained[len(supervisor.contained)-1]
	if latest.Binding.Epoch <= stale.Binding.Epoch || latest.StopID != stale.StopID || latest.Binding.Position != stale.Binding.Position {
		t.Errorf("resumed command = %+v after %+v", latest, stale)
	}
	expectStopStatus(t, second, request, StopStale)
	if again := mustStop(t, second, request); again != receipt {
		t.Errorf("receipt after a lost response = %+v, want %+v", again, receipt)
	}
	if _, _, err := submitStopEffect(t, second, "after", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Errorf("work after the restart = %v", err)
	}
	if state, _, err := submitStopEffect(t, second, "before", unchangedEffect); err != nil && !errors.Is(err, provider.ErrIdempotencyConflict) {
		t.Errorf("replay after the restart = %s, %v", state, err)
	}
	supervisor.observe = nil
	expectStopStatus(t, second, request, StopStopped)
	closeStopOwner(t, second)

	if owner, err := newSupervisedOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{Store: newRetainedLedger(t), Authority: startupAuthority{}, Clock: testStartupClock}, supervisor); err == nil || owner != nil {
		t.Error("an empty ledger replaced the retained journal")
	}
}

func TestStopEvidence(t *testing.T) {
	now := testStartupClock()
	changes := map[string]struct {
		change func(*execution.StopObservation)
		want   StopStatus
	}{
		"current cessation": {func(*execution.StopObservation) {}, StopStopped},
		"active work":       {func(o *execution.StopObservation) { o.Stopped = false }, StopPending},
		"expired":           {func(o *execution.StopObservation) { o.ExpiresAt = now }, StopMissing},
		"long validity":     {func(o *execution.StopObservation) { o.ExpiresAt = now.Add(time.Hour) }, StopMissing},
		"before the stop":   {func(o *execution.StopObservation) { o.ObservedAt = now.Add(-time.Second) }, StopMissing},
		"in the future":     {func(o *execution.StopObservation) { o.ObservedAt = now.Add(time.Millisecond) }, StopMissing},
		"missing sequence":  {func(o *execution.StopObservation) { o.Sequence = 0 }, StopMissing},
		"wrong execution":   {func(o *execution.StopObservation) { o.Command.Binding.ExecutionID = "run:other" }, StopMissing},
		"wrong stop":        {func(o *execution.StopObservation) { o.Command.StopID = "other" }, StopMissing},
		"wrong revision":    {func(o *execution.StopObservation) { o.Command.Revision++ }, StopMissing},
		"wrong boundary":    {func(o *execution.StopObservation) { o.Command.Boundary = "other" }, StopMissing},
		"old epoch":         {func(o *execution.StopObservation) { o.Command.Binding.Epoch-- }, StopMissing},
	}
	for name, c := range changes {
		t.Run(name, func(t *testing.T) {
			supervisor := &testSupervisor{boundaries: []string{"native"}}
			owner, _ := supervisedOwner(t, supervisor)
			defer closeStopOwner(t, owner)
			request := stopRequest(owner.scope, "stop-1", 1)
			mustStop(t, owner, request)
			view, err := owner.loadStop(t.Context(), owner.scope)
			if err != nil || evaluateStop(view, now) != StopMissing {
				t.Fatalf("a receipt gave evidence: %+v, %v", view, err)
			}
			supervisor.observe = func(_ execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
				c.change(&o)
				return o, nil
			}
			expectStopStatus(t, owner, request, c.want)
		})
	}
}

func TestStopCoverage(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	expectStopStatus(t, owner, request, StopStopped)
	supervisor.boundaries = []string{"native", "detached"}
	supervisor.observe = func(command execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
		if command.Boundary == "detached" {
			return execution.StopObservation{}, errSupervisor
		}
		return o, nil
	}
	expectStopStatus(t, owner, request, StopMissing)
	supervisor.observe = func(_ execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
		o.Stopped = o.Command.Boundary != "detached"
		return o, nil
	}
	expectStopStatus(t, owner, request, StopPending)
	supervisor.observe = nil
	expectStopStatus(t, owner, request, StopStopped)
	mustStop(t, owner, stopRequest(owner.scope, "stop-2", 2))
	if _, err := EmergencyStatus(t.Context(), owner, stopOperator, request); !errors.Is(err, provider.ErrConflict) {
		t.Errorf("status of the replaced stop = %v", err)
	}
	view, err := owner.loadStop(t.Context(), owner.scope)
	if err != nil || evaluateStop(view, testStartupClock()) != StopMissing {
		t.Errorf("the new revision kept old evidence: %v", err)
	}
	if got := evaluateStop(provider.StopView{Epoch: 1, Boundaries: []string{"native"}, Evidence: []execution.StopObservation{{
		Command: execution.StopCommand{Binding: execution.Binding{Epoch: 1}, Boundary: "native"}, ExpiresAt: testStartupClock(), Stopped: true,
	}}}, testStartupClock()); got != StopStale {
		t.Errorf("expired evidence = %s", got)
	}
}

func TestStopUnsupported(t *testing.T) {
	ledger := newRetainedLedger(t)
	plain, err := newRuntimeOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{Store: ledger, Authority: startupAuthority{}, Clock: testStartupClock})
	if err != nil {
		t.Fatal(err)
	}
	if state, _, submitErr := submitStopEffect(t, plain, "before", unchangedEffect); submitErr != nil || state != stateSucceeded {
		t.Fatalf("effect without a supervisor = %s, %v", state, submitErr)
	}
	request := stopRequest(plain.scope, "stop-1", 1)
	mustStop(t, plain, request)
	expectStopStatus(t, plain, request, StopUnsupported)
	if _, _, submitErr := submitStopEffect(t, plain, "after", unchangedEffect); !execution.IsEmergencyStop(submitErr) {
		t.Errorf("work after a stop without a supervisor = %v", submitErr)
	}
	closeStopOwner(t, plain)

	protected := newRetainedLedger(t)
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner := openStopOwner(t, protected, supervisor)
	if _, _, err = submitStopEffect(t, owner, "protected", unchangedEffect); err != nil {
		t.Fatal(err)
	}
	supervisor.boundaries = nil
	state, code, err := submitStopEffect(t, owner, "uncovered", func(context.Context, binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		t.Error("an effect started without a boundary")
		return runtimecontract.ApplyResult{}, nil
	})
	if err != nil || state != stateCancelled || code == "" {
		t.Errorf("uncovered effect = %s, %s, %v", state, code, err)
	}
	closeStopOwner(t, owner)
	legacy, err := newRuntimeOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{Store: protected, Authority: startupAuthority{}, Clock: testStartupClock})
	if err != nil {
		t.Fatal(err)
	}
	defer closeStopOwner(t, legacy)
	if _, _, err = submitStopEffect(t, legacy, "legacy", unchangedEffect); !errors.Is(err, execution.ErrStopUnsupported) {
		t.Errorf("unprotected owner of a protected ledger = %v", err)
	}
	bare, _ := emptyOwner(t)
	if _, err = EmergencyStop(t.Context(), bare, stopOperator, stopRequest(bare.scope, "stop-1", 1)); !errors.Is(err, execution.ErrStopUnsupported) {
		t.Errorf("stop without a journal = %v", err)
	}
	_, err = NewWithSupervisor(&runtimeTarget{name: "stub"}, Options{Store: struct{ provider.AtomicStore }{store.NewMemory()}, Authority: startupAuthority{}}, supervisor)
	if !errors.Is(err, execution.ErrStopUnsupported) {
		t.Errorf("supervised owner without a journal = %v", err)
	}
	if _, err = NewWithSupervisor(&runtimeTarget{name: "stub"}, Options{Store: store.NewMemory(), Authority: startupAuthority{}}, nil); err == nil {
		t.Error("a supervised owner opened without a supervisor")
	}
}

func TestStopExpiry(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	var grants []execution.EffectGrant
	capture := func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		grants = append(grants, execution.EffectGrants(ctx)...)
		return unchangedEffect(ctx, snapshot)
	}
	for _, key := range []string{"one", "two"} {
		if _, _, err := submitStopEffect(t, owner, key, capture); err != nil {
			t.Fatal(err)
		}
	}
	if len(grants) != 2 || grants[0].GrantID == grants[1].GrantID || !sameWire(grants[0], supervisor.grants[0]) {
		t.Fatalf("grants = %+v", grants)
	}
	deadline := testStartupClock().Add(owner.supervision.Execution)
	for _, grant := range grants {
		if !grant.Deadline.Equal(deadline) || grant.RequestDigest == "" || grant.Attempt != 1 || grant.Binding.JournalID == "" || grant.Binding.Epoch != owner.generation {
			t.Errorf("grant = %+v", grant)
		}
	}
}

func TestStopDetached(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	release := make(chan struct{})
	blocked := func(context.Context) { <-release }
	supervisor.onContain = blocked
	ctx, cancel := context.WithCancel(t.Context())
	supervisor.onStop = func(context.Context) { cancel() }
	request := stopRequest(owner.scope, "stop-1", 1)
	owner.supervision.Admission = 100 * time.Millisecond
	if _, err := EmergencyStop(ctx, owner, stopOperator, request); err != nil {
		t.Fatalf("a blocked command removed the receipt: %v", err)
	}
	if _, contained, stopped := supervisor.counts(); contained != 1 || stopped != 1 {
		t.Errorf("commands = %d, %d", contained, stopped)
	}
	close(release)
	supervisor.onContain, supervisor.onStop = nil, nil
	expectStopStatus(t, owner, request, StopStopped)
}

func TestStopClear(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	request := stopRequest(owner.scope, "stop-1", 1)
	mustStop(t, owner, request)
	expectStopStatus(t, owner, request, StopStopped)
	// The embedding control returns to its idle state.
	supervisor.mu.Lock()
	supervisor.contained, supervisor.stopped = nil, nil
	supervisor.observe = func(_ execution.StopCommand, o execution.StopObservation) (execution.StopObservation, error) {
		o.Stopped = false
		return o, nil
	}
	supervisor.mu.Unlock()
	expectStopStatus(t, owner, request, StopPending)
	if _, _, err := submitStopEffect(t, owner, "resumed", unchangedEffect); !execution.IsEmergencyStop(err) {
		t.Errorf("a cleared control resumed the execution: %v", err)
	}
}

func TestStopCapacity(t *testing.T) {
	supervisor := &testSupervisor{boundaries: []string{"native"}}
	owner, _ := supervisedOwner(t, supervisor)
	defer closeStopOwner(t, owner)
	release := make(chan struct{})
	var busy, ready sync.WaitGroup
	for range owner.supervision.ControlCapacity {
		ready.Add(1)
		busy.Go(func() {
			_, _ = boundedCall(t.Context(), owner, execution.Control, time.Minute, func(context.Context) (struct{}, error) {
				ready.Done()
				<-release
				return struct{}{}, nil
			})
		})
	}
	ready.Wait()
	mustStop(t, owner, stopRequest(owner.scope, "stop-1", 1))
	close(release)
	busy.Wait()
}
