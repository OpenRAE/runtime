package control

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/clock"
	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const (
	emergencyStopAction   = "emergency_stop"
	emergencyStatusAction = "emergency_status"
)

// StopRequest identifies one emergency stop of an execution.
// ExecutionID is a run scope, an experiment ID or an operation ID.
type StopRequest struct {
	ExecutionID, StopID string
	Revision            int64
}

// StopReceipt confirms the ledger write of a stop. It does not confirm cessation.
type StopReceipt struct {
	Request             StopRequest
	Target, Run, RootID string
	Cause               execution.StopCause
}

// StopStatus is the current evidence for a retained stop.
type StopStatus string

const (
	// StopMissing shows that a boundary has no evidence.
	StopMissing StopStatus = "missing"
	// StopStale shows that a boundary has expired evidence or evidence from an old owner.
	StopStale StopStatus = "stale"
	// StopPending shows current evidence that work continues.
	StopPending StopStatus = "pending"
	// StopUnsupported shows that no supervisor can enforce the stop.
	StopUnsupported StopStatus = "unsupported"
	// StopStopped shows current evidence of cessation at each boundary.
	StopStopped StopStatus = "stopped"
)

// NewWithSupervisor opens an owner that needs a grant for each backend effect.
//
//nolint:ireturn // The approved runtime API exposes this interface.
func NewWithSupervisor(target Target, options Options, supervisor execution.Supervisor) (ControlPlane, error) {
	if !componentPresent(supervisor) {
		return nil, invalidCommand()
	}
	owner, err := newSupervisedOwner(context.Background(), target, options, supervisor)
	if err != nil {
		return nil, err
	}
	return owner, nil
}

// EmergencyStop retains the stop, prevents more work and then commands the backend supervisor.
// The receipt does not depend on the result of the commands.
func EmergencyStop(ctx context.Context, plane ControlPlane, identity Identity, request StopRequest) (StopReceipt, error) {
	owner, err := admittedOwner(plane)
	if err != nil {
		return StopReceipt{}, err
	}
	return valueFree(owner.emergencyStop(ctx, identity, request))
}

// EmergencyStatus gets new evidence for the retained stop and evaluates it.
func EmergencyStatus(ctx context.Context, plane ControlPlane, identity Identity, request StopRequest) (StopStatus, error) {
	owner, err := admittedOwner(plane)
	if err != nil {
		return "", err
	}
	return valueFree(owner.emergencyStatus(ctx, identity, request))
}

// authorizeStop does not use the capacity of ordinary controls.
func (p *runtimeOwner) authorizeStop(ctx context.Context, identity Identity, request StopRequest, action string) error {
	stops := p.directory.stops
	adapter := p.adapter
	if stops != nil {
		adapter = stops.admission
	}
	if err := p.authorizeOn(ctx, adapter, identity, action); err != nil {
		return err
	}
	if !slices.Contains(identityScopes(identity), operatorScope) {
		return fault.New(fault.Authorization, "runtime-emergency-stop-forbidden", nil)
	}
	switch {
	case stops == nil:
		return execution.ErrStopUnsupported
	case !validReference(request.ExecutionID) || !validReference(request.StopID) || request.Revision < 1:
		return invalidCommand()
	}
	return nil
}

func (p *runtimeOwner) emergencyStop(ctx context.Context, identity Identity, request StopRequest) (StopReceipt, error) {
	if !componentPresent(identity) {
		return StopReceipt{}, fault.New(fault.Authorization, "runtime-identity-invalid", nil)
	}
	actor, scopes := identity.ActorRef(), identityScopes(identity)
	if err := p.authorizeStop(ctx, identity, request, emergencyStopAction); err != nil {
		return StopReceipt{}, err
	}
	root := p.directory.root
	path, run, err := p.locateExecution(ctx, request.ExecutionID)
	if err != nil {
		return StopReceipt{}, err
	}
	now := clock.Read(root.clock)
	bound := root.executionBinding(path, run)
	admission := provider.StopAdmission{
		Record: provider.StopRecord{ActorID: actor, Scopes: scopes, RecordedAt: now,
			Command: execution.StopCommand{Binding: bound, StopID: request.StopID, Revision: request.Revision, Cause: execution.EmergencyStop}},
		Ancestors: path[:len(path)-1],
		Audit: provider.AuditEvent{Timestamp: referenceTimestamp(now), Action: emergencyStopAction, Identity: actor,
			Target: p.targetRef(), Allowed: true, Details: singleCount()},
	}
	record, err := root.commitStop(ctx, admission)
	if err != nil {
		return StopReceipt{}, err
	}
	root.enforceStop(context.WithoutCancel(ctx), request.ExecutionID)
	bound = record.Command.Binding
	return StopReceipt{Request: request, Target: bound.Target, Run: bound.Run, RootID: bound.RootID, Cause: record.Command.Cause}, nil
}

func (p *runtimeOwner) commitStop(ctx context.Context, admission provider.StopAdmission) (provider.StopRecord, error) {
	return storeCall(ctx, p, func(ctx context.Context) (provider.StopRecord, error) {
		return p.directory.stops.store.CommitStop(ctx, admission)
	})
}

func (p *runtimeOwner) loadStop(ctx context.Context, id string) (provider.StopView, error) {
	return storeCall(ctx, p, func(ctx context.Context) (provider.StopView, error) {
		return p.directory.stops.store.LoadStop(ctx, id)
	})
}

// enforceStop commands each known boundary. A failed command leaves the evidence incomplete.
func (p *runtimeOwner) enforceStop(ctx context.Context, id string) {
	if p.directory.stops.supervisor == nil {
		return
	}
	view, err := p.loadStop(ctx, id)
	if err != nil || view.Stop == nil {
		return
	}
	// The journal already has the stop. A failed discovery keeps the known boundaries.
	view, _, _ = p.discoverBoundaries(ctx, p.directory.stops.contain, view)
	p.deliverStops(ctx, stopCommands(view))
}

// stopCommands gives the retained stop for each boundary under the current epoch.
func stopCommands(view provider.StopView) []execution.StopCommand {
	if view.Stop == nil {
		return nil
	}
	commands := make([]execution.StopCommand, len(view.Boundaries))
	for i, boundary := range view.Boundaries {
		commands[i] = view.Stop.Command
		commands[i].Binding.Epoch, commands[i].Boundary = view.Epoch, boundary
	}
	return commands
}

// deliverStops sends Contain and Stop at the same time, so one blocked method does not prevent the other.
func (p *runtimeOwner) deliverStops(ctx context.Context, commands []execution.StopCommand) {
	stops := p.directory.stops
	slots := make(chan struct{}, stopCallCapacity)
	var pending sync.WaitGroup
	for _, command := range commands {
		slots <- struct{}{}
		pending.Go(func() {
			defer func() { <-slots }()
			var methods sync.WaitGroup
			methods.Go(func() { p.sendStop(ctx, stops.contain, command, stops.supervisor.Contain) })
			methods.Go(func() { p.sendStop(ctx, stops.stop, command, stops.supervisor.Stop) })
			methods.Wait()
		})
	}
	pending.Wait()
}

func (p *runtimeOwner) sendStop(ctx context.Context, adapter execution.Adapter, command execution.StopCommand,
	send func(context.Context, execution.StopCommand) error) {
	// Only an observation shows the result, so the error of a command has no effect on the status.
	_, _ = adapterCall(ctx, p, adapter, execution.Control, p.supervision.Admission, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, send(ctx, command)
	})
}

func executionNotFound() error {
	return fault.New(fault.NotFound, "runtime-emergency-stop-execution-not-found", nil)
}

// locateExecution gives the path and the run scope of an execution that this plane can see.
func (p *runtimeOwner) locateExecution(ctx context.Context, id string) ([]string, string, error) {
	root := p.directory.root
	view, err := root.loadStop(ctx, id)
	if err != nil {
		return nil, "", err
	}
	path, run := []string{id}, root.scope
	switch {
	case view.Execution.ExecutionID != "":
		path, run = append(slices.Clone(view.Ancestors), id), view.Execution.Run
	case id != root.scope:
		path, run, err = p.searchExecution(ctx, id)
	}
	if err != nil {
		return nil, "", err
	}
	if p != root && run != p.scope {
		return nil, "", executionNotFound()
	}
	return path, run, nil
}

// singleCount is the audit detail of one action.
func singleCount() map[string]any { return map[string]any{"count": 1} }

type executionPlace struct {
	path []string
	run  string
}

// searchExecution finds an execution that the journal does not know.
func (p *runtimeOwner) searchExecution(ctx context.Context, id string) ([]string, string, error) {
	owners, places, err := p.stopScopes(ctx, id)
	if err != nil {
		return nil, "", err
	}
	var failure error
	for _, owner := range owners {
		records, loadErr := storeCall(ctx, owner, owner.store.LoadRecords)
		if loadErr != nil {
			failure = loadErr
			continue
		}
		if record := retainedOperationAt(records, id); record != nil {
			path, pathErr := owner.operationPath(ctx, record)
			if pathErr != nil {
				return nil, "", pathErr
			}
			places = append(places, executionPlace{path, owner.scope})
		}
	}
	switch {
	case len(places) == 1:
		return places[0].path, places[0].run, nil
	case len(places) > 1:
		return nil, "", provider.ErrConflict
	case failure != nil:
		return nil, "", failure
	}
	return nil, "", executionNotFound()
}

// stopScopes gives the owners to search and each run or experiment with the ID.
func (p *runtimeOwner) stopScopes(ctx context.Context, id string) ([]*runtimeOwner, []executionPlace, error) {
	root := p.directory.root
	if p != root {
		if id == p.scope {
			return nil, []executionPlace{{p.runPath(), p.scope}}, nil
		}
		return []*runtimeOwner{p}, nil, nil
	}
	limited, cancel := context.WithTimeout(ctx, p.supervision.Commit)
	defer cancel()
	if !tryLockUntilCanceled(limited, p.directory.gate.TryLock) {
		return nil, nil, limited.Err()
	}
	defer p.directory.gate.Unlock()
	owners := []*runtimeOwner{p}
	var places []executionPlace
	for _, child := range p.directory.mounts {
		if !child.closed.Load() {
			owners = append(owners, child)
		}
	}
	if child := p.directory.mounts[id]; child != nil {
		places = append(places, executionPlace{child.runPath(), id})
	} else if p.directory.opened[id] != "" {
		places = append(places, executionPlace{[]string{root.scope, id}, id})
	}
	if _, found := p.experiments.Load(id); found {
		places = append(places, executionPlace{[]string{root.scope, id}, root.scope})
	}
	return owners, places, nil
}

func (p *runtimeOwner) emergencyStatus(ctx context.Context, identity Identity, request StopRequest) (StopStatus, error) {
	if err := p.authorizeStop(ctx, identity, request, emergencyStatusAction); err != nil {
		return "", err
	}
	root := p.directory.root
	view, err := root.loadStop(ctx, request.ExecutionID)
	if err != nil {
		return "", err
	}
	if view.Stop == nil || p != root && view.Execution.Run != p.scope {
		return "", executionNotFound()
	}
	command := view.Stop.Command
	if command.StopID != request.StopID || command.Revision != request.Revision {
		return "", provider.ErrConflict
	}
	if p.directory.stops.supervisor == nil {
		return StopUnsupported, nil
	}
	return root.refreshStop(ctx, view)
}

// refreshStop finds each boundary, observes it and evaluates the retained evidence.
func (p *runtimeOwner) refreshStop(ctx context.Context, view provider.StopView) (StopStatus, error) {
	command := view.Stop.Command
	view, supported, err := p.discoverBoundaries(ctx, p.directory.stops.observe, view)
	if err != nil {
		return "", err
	}
	if !supported || evaluateStop(view, clock.Read(p.clock)) != StopStopped {
		p.deliverStops(ctx, stopCommands(view))
	}
	if !supported {
		return StopUnsupported, nil
	}
	if err = p.observeStops(ctx, view); err != nil {
		return "", err
	}
	current, err := p.loadStop(ctx, command.Binding.ExecutionID)
	if err != nil {
		return "", err
	}
	if current.Stop == nil || current.Stop.Command != command {
		return "", provider.ErrConflict
	}
	return evaluateStop(current, clock.Read(p.clock)), nil
}

// discoverBoundaries adds the current boundaries of the supervisor to the retained stop.
// The retained boundaries stay if the supervisor reports none, but the stop is then unsupported.
func (p *runtimeOwner) discoverBoundaries(ctx context.Context, adapter execution.Adapter, view provider.StopView) (provider.StopView, bool, error) {
	bound := view.Stop.Command.Binding
	bound.Epoch = view.Epoch
	boundaries, err := p.supervisorBoundaries(ctx, adapter, bound)
	if err != nil {
		return view, false, err
	}
	next, err := p.addBoundaries(ctx, view, boundaries)
	return next, len(boundaries) > 0, err
}

// addBoundaries commits the boundaries that the retained stop does not have.
func (p *runtimeOwner) addBoundaries(ctx context.Context, view provider.StopView, boundaries []string) (provider.StopView, error) {
	if !slices.ContainsFunc(boundaries, func(b string) bool { return !slices.Contains(view.Boundaries, b) }) {
		return view, nil
	}
	if _, err := p.commitStop(ctx, provider.StopAdmission{Record: *view.Stop, Ancestors: view.Ancestors, Boundaries: boundaries}); err != nil {
		return view, err
	}
	next, err := p.loadStop(ctx, view.Stop.Command.Binding.ExecutionID)
	if err != nil {
		return view, err
	}
	return next, nil
}

// observeStops retains each admissible observation. A refused observation leaves the evidence as it is.
// An error shows that a current observation was not retained, so the older evidence is not a result.
func (p *runtimeOwner) observeStops(ctx context.Context, view provider.StopView) error {
	stops := p.directory.stops
	commands := stopCommands(view)
	observations := make([]*execution.StopObservation, len(commands))
	var pending sync.WaitGroup
	for i, command := range commands {
		pending.Go(func() {
			observation, err := adapterCall(ctx, p, stops.observe, execution.Control, p.supervision.Observation, func(ctx context.Context) (execution.StopObservation, error) {
				return stops.supervisor.ObserveStop(ctx, command)
			})
			if err == nil && p.admissibleObservation(observation, command, view.Stop.RecordedAt) {
				observations[i] = &observation
			}
		})
	}
	pending.Wait()
	for _, observation := range observations {
		if observation != nil {
			stops.unretained.add(*observation)
		}
	}
	// One write at a time stays in the capacity of the store.
	var failure error
	for _, command := range commands {
		if observation, found := stops.unretained.get(command); found {
			failure = errors.Join(failure, p.retainObservation(ctx, observation))
		}
	}
	return failure
}

// stopObservations keeps each received observation until the ledger retains it or newer evidence.
// A later status call thus cannot use older evidence that an observation contradicts.
type stopObservations struct {
	mu   sync.Mutex
	rows map[[2]string]execution.StopObservation
}

func observationKey(command execution.StopCommand) [2]string {
	return [2]string{command.Binding.ExecutionID, command.Boundary}
}

// add keeps the observation. An observation of active work stays unless the sequence of the new one is higher.
func (o *stopObservations) add(observation execution.StopObservation) {
	o.mu.Lock()
	defer o.mu.Unlock()
	key := observationKey(observation.Command)
	prior, found := o.rows[key]
	if found && prior.Command == observation.Command && !prior.Stopped && prior.Sequence >= observation.Sequence {
		return
	}
	if o.rows == nil {
		o.rows = make(map[[2]string]execution.StopObservation)
	}
	o.rows[key] = observation
}

func (o *stopObservations) get(command execution.StopCommand) (execution.StopObservation, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	observation, found := o.rows[observationKey(command)]
	return observation, found && observation.Command == command
}

func (o *stopObservations) remove(observation execution.StopObservation) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if key := observationKey(observation.Command); o.rows[key] == observation {
		delete(o.rows, key)
	}
}

// retainObservation writes the observation. Newer evidence of the same command can replace it.
func (p *runtimeOwner) retainObservation(ctx context.Context, observation execution.StopObservation) error {
	stops := p.directory.stops
	_, err := storeCall(ctx, p, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, stops.store.CommitStopEvidence(ctx, observation)
	})
	if err != nil {
		current, loadErr := p.loadStop(ctx, observation.Command.Binding.ExecutionID)
		if loadErr != nil {
			return errors.Join(err, loadErr)
		}
		if !slices.ContainsFunc(current.Evidence, func(retained execution.StopObservation) bool { return replacesObservation(retained, observation) }) {
			return err
		}
	}
	stops.unretained.remove(observation)
	return nil
}

// replacesObservation reports whether the retained evidence is as good as the observation or newer.
// A boundary can restart its sequence. Retained cessation thus never replaces a later observation of active work.
func replacesObservation(retained, observation execution.StopObservation) bool {
	if retained.Command != observation.Command || retained.Sequence < observation.Sequence {
		return false
	}
	if !retained.Stopped || observation.Stopped {
		return true
	}
	return retained.Sequence > observation.Sequence && !observation.ObservedAt.After(retained.ObservedAt)
}

func (p *runtimeOwner) admissibleObservation(observation execution.StopObservation, command execution.StopCommand, recorded time.Time) bool {
	now := clock.Read(p.clock)
	return observation.Command == command && observation.Sequence > 0 &&
		!observation.ObservedAt.Before(recorded) && !observation.ObservedAt.After(now) && observation.ExpiresAt.After(now) &&
		observation.ExpiresAt.Sub(observation.ObservedAt) <= p.supervision.Observation
}

// evaluateStop gives stopped only if each boundary has current evidence of cessation.
func evaluateStop(view provider.StopView, now time.Time) StopStatus {
	if len(view.Boundaries) == 0 {
		return StopUnsupported
	}
	found := make(map[StopStatus]bool)
	for _, boundary := range view.Boundaries {
		found[boundaryStatus(view, boundary, now)] = true
	}
	for _, status := range []StopStatus{StopMissing, StopStale, StopPending} {
		if found[status] {
			return status
		}
	}
	return StopStopped
}

func boundaryStatus(view provider.StopView, boundary string, now time.Time) StopStatus {
	place := slices.IndexFunc(view.Evidence, func(o execution.StopObservation) bool { return o.Command.Boundary == boundary })
	if place < 0 {
		return StopMissing
	}
	evidence := view.Evidence[place]
	switch {
	case evidence.Command.Binding.Epoch != view.Epoch || !now.Before(evidence.ExpiresAt):
		return StopStale
	case !evidence.Stopped:
		return StopPending
	default:
		return StopStopped
	}
}

// admitStops verifies the retained journal and starts a new owner epoch before recovery.
func (p *runtimeOwner) admitStops(ctx context.Context) error {
	stops := p.directory.stops
	if stops == nil || p.directory.root != p {
		return nil
	}
	view, err := p.loadStop(ctx, p.scope)
	if err != nil {
		return err
	}
	stops.protected = view.Protected
	if stops.supervisor == nil {
		return nil
	}
	if err = p.verifyJournal(ctx, view); err != nil {
		return err
	}
	if err = p.admitGeneration(ctx); err != nil {
		return err
	}
	stops.epoch = p.generation
	// The supervisor retains the position of the new epoch before the owner uses the epoch.
	if view, err = p.loadStop(ctx, p.scope); err != nil {
		return err
	}
	return p.verifyJournal(ctx, view)
}

func (p *runtimeOwner) verifyJournal(ctx context.Context, view provider.StopView) error {
	stops := p.directory.stops
	bound := p.executionBinding([]string{p.scope}, p.scope)
	bound.JournalID, bound.Position, bound.Epoch = view.JournalID, view.Position, view.Epoch
	if _, err := adapterCall(ctx, p, stops.admission, execution.Control, p.supervision.Admission, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, stops.supervisor.VerifyJournal(ctx, bound)
	}); err != nil {
		return fault.New(fault.EvidenceIntegrity, "runtime-emergency-stop-journal-refused", err)
	}
	return nil
}

// resumeStops commands each retained stop again under the new epoch.
func (p *runtimeOwner) resumeStops(ctx context.Context) error {
	stops := p.directory.stops
	if stops == nil || stops.supervisor == nil || p.directory.root != p {
		return nil
	}
	records, err := storeCall(ctx, p, stops.store.LoadStopRecords)
	if err != nil {
		return err
	}
	views := make([]provider.StopView, len(records))
	var commands []execution.StopCommand
	for i, record := range records {
		if views[i], err = p.loadStop(ctx, record.Command.Binding.ExecutionID); err != nil {
			return err
		}
		commands = append(commands, stopCommands(views[i])...)
	}
	var pending sync.WaitGroup
	pending.Go(func() { p.deliverResumed(ctx, commands) })
	// An interrupted stop can have a boundary that the journal does not have.
	// A blocked delivery does not delay the discovery, because each has its own time limit.
	found := make([][]string, len(views))
	var discovery sync.WaitGroup
	for i, view := range views {
		discovery.Go(func() {
			bound := view.Stop.Command.Binding
			bound.Epoch = view.Epoch
			// Each status call does a failed discovery again before it gives a result.
			found[i], _ = p.supervisorBoundaries(ctx, stops.observe, bound)
		})
	}
	discovery.Wait()
	var added []execution.StopCommand
	for i, view := range views {
		next, addErr := p.addBoundaries(ctx, view, found[i])
		if addErr != nil {
			continue
		}
		added = append(added, slices.DeleteFunc(stopCommands(next), func(c execution.StopCommand) bool { return slices.Contains(view.Boundaries, c.Boundary) })...)
	}
	p.deliverResumed(ctx, added)
	pending.Wait()
	return nil
}

func (p *runtimeOwner) deliverResumed(ctx context.Context, commands []execution.StopCommand) {
	limited, cancel := context.WithTimeout(ctx, p.supervision.Execution)
	defer cancel()
	p.deliverStops(limited, commands)
}
