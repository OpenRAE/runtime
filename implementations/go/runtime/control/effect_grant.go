package control

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/clock"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const stopCallCapacity = 64

// stopInstallation is the stop authority of one root owner and its mounted runs.
// Each class of supervisor call has its own capacity.
type stopInstallation struct {
	store                                     provider.StopStore
	supervisor                                execution.Supervisor
	admission, grants, contain, stop, observe execution.LocalAdapter
	epoch                                     int64
	protected                                 bool
	unretained                                stopObservations
}

func newStopInstallation(store provider.AtomicStore, supervisor execution.Supervisor) (*stopInstallation, error) {
	journal, supported := store.(provider.StopStore)
	if !supported {
		if supervisor != nil {
			return nil, execution.ErrStopUnsupported
		}
		return nil, nil //nolint:nilnil // A store without a stop journal keeps the original behavior.
	}
	stops := &stopInstallation{store: journal, supervisor: supervisor}
	for _, adapter := range []*execution.LocalAdapter{&stops.admission, &stops.grants, &stops.contain, &stops.stop, &stops.observe} {
		var err error
		if *adapter, err = execution.NewLocal(1, stopCallCapacity, 1); err != nil {
			return nil, err
		}
	}
	return stops, nil
}

func (s *stopInstallation) close() error {
	return errors.Join(s.admission.Close(), s.grants.Close(), s.contain.Close(), s.stop.Close(), s.observe.Close())
}

// effectRefusedError reports an effect that did not start.
type effectRefusedError struct{ cause error }

func (e *effectRefusedError) Error() string { return e.cause.Error() }

func (e *effectRefusedError) Unwrap() error { return e.cause }

// refusedEffect gives the settlement of an effect that did not start.
func refusedEffect(err error) (settlement, bool) {
	refused, ok := errors.AsType[*effectRefusedError](err)
	if !ok {
		return settlement{}, false
	}
	if execution.IsEmergencyStop(refused) {
		return emergencySettlement(stateCancelled), true
	}
	return effectRefusal(stateCancelled, "effect-grant-unavailable", "The runtime could not establish the authority for the effect."), true
}

func emergencySettlement(state string) settlement {
	return effectRefusal(state, string(execution.EmergencyStop), "An emergency stop prevented more work.")
}

// runPath gives the retained ancestry of this run from the root.
func (p *runtimeOwner) runPath() []string {
	root := p.directory.root
	if root == p {
		return []string{p.scope}
	}
	path := []string{root.scope}
	if p.parentID != "" {
		path = append(path, p.parentID)
	}
	return append(path, p.scope)
}

// operationPath gives the ancestry of a retained operation and then its ID.
func (p *runtimeOwner) operationPath(ctx context.Context, record provider.OperationRecord) ([]string, error) {
	id, _ := record.Receipt().OperationId.Value()
	operations := []string{id}
	parent := record.AdmissionContext().ParentOperationID
	if parent != nil {
		records, err := storeCall(ctx, p, p.store.LoadRecords)
		if err != nil {
			return nil, err
		}
		for parent != nil {
			retained := retainedOperationAt(records, *parent)
			if retained == nil || len(operations) > stopCallCapacity {
				return nil, provider.ErrConflict
			}
			operations = append(operations, *parent)
			parent = retained.AdmissionContext().ParentOperationID
		}
	}
	slices.Reverse(operations)
	return append(p.runPath(), operations...), nil
}

// checkStop refuses work if the journal has a stop on the path.
func (p *runtimeOwner) checkStop(ctx context.Context, path ...string) error {
	stops := p.directory.stops
	switch {
	case stops == nil:
		return nil
	case stops.supervisor == nil && stops.protected:
		return execution.ErrStopUnsupported
	}
	stopped, err := storeCall(ctx, p.directory.root, func(ctx context.Context) (bool, error) {
		return stops.store.ExecutionStopped(ctx, path)
	})
	if err != nil {
		return err
	}
	if stopped {
		return execution.ErrEmergencyStop
	}
	return nil
}

func (p *runtimeOwner) checkOperationStop(ctx context.Context, record provider.OperationRecord) error {
	if p.directory.stops == nil {
		return nil
	}
	path, err := p.operationPath(ctx, record)
	if err != nil {
		return err
	}
	return p.checkStop(ctx, path...)
}

// startEffect gets a grant for each operation and then makes one backend call.
// An effectRefusedError shows that the call did not start.
//
//nolint:ireturn // The type parameter preserves the concrete result type.
func startEffect[T any](ctx context.Context, p *runtimeOwner, budget time.Duration, records []provider.OperationRecord,
	f func(context.Context) (T, error)) (T, error) {
	granted, left, err := p.grantEffects(ctx, budget, records)
	if err != nil {
		var zero T
		return zero, err
	}
	return boundedCall(granted, p, execution.Effect, left, f)
}

// grantEffects gives the context and the time that remain for one backend call.
func (p *runtimeOwner) grantEffects(ctx context.Context, budget time.Duration, records []provider.OperationRecord) (context.Context, time.Duration, error) {
	stops := p.directory.stops
	if stops == nil {
		return ctx, budget, nil
	}
	if stops.supervisor == nil {
		for _, record := range records {
			if err := p.checkOperationStop(ctx, record); err != nil {
				return nil, 0, &effectRefusedError{err}
			}
		}
		return ctx, budget, nil
	}
	elapsed := clock.StartElapsed()
	deadline := clock.Read(p.directory.root.clock).Add(budget)
	grants := make([]execution.EffectGrant, len(records))
	for i, record := range records {
		var err error
		if grants[i], err = p.grantEffect(ctx, record, deadline); err != nil {
			return nil, 0, &effectRefusedError{err}
		}
	}
	left := (budget - elapsed()).Truncate(time.Millisecond)
	switch {
	case len(grants) == 0:
		return nil, 0, &effectRefusedError{execution.ErrStopUnsupported}
	case left < time.Millisecond:
		return nil, 0, &effectRefusedError{context.DeadlineExceeded}
	}
	return execution.WithEffectGrants(ctx, grants...), left, nil
}

func (p *runtimeOwner) grantEffect(ctx context.Context, record provider.OperationRecord, deadline time.Time) (execution.EffectGrant, error) {
	root, stops := p.directory.root, p.directory.stops
	path, err := p.operationPath(ctx, record)
	if err != nil {
		return execution.EffectGrant{}, err
	}
	bound := root.executionBinding(path, p.scope)
	boundaries, err := root.supervisorBoundaries(ctx, stops.grants, bound)
	if err != nil {
		return execution.EffectGrant{}, err
	}
	if len(boundaries) == 0 {
		return execution.EffectGrant{}, execution.ErrStopUnsupported
	}
	proposal := provider.EffectAdmission{
		Grant: execution.EffectGrant{Binding: bound, Ancestors: path[:len(path)-1], GrantID: "grant:" + operationID(),
			RequestDigest: record.AdmissionContext().RequestCommitment, Deadline: deadline},
		Boundaries: boundaries,
	}
	grant, err := storeCall(ctx, root, func(ctx context.Context) (execution.EffectGrant, error) {
		return stops.store.GrantEffect(ctx, proposal)
	})
	if err != nil {
		return execution.EffectGrant{}, err
	}
	if _, err = adapterCall(ctx, root, stops.grants, execution.Control, root.supervision.Admission, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, stops.supervisor.AuthorizeEffect(ctx, grant)
	}); err != nil {
		// A supervisor that retained a stop refuses the grant. The ledger gives the cause.
		if stopErr := p.checkStop(context.WithoutCancel(ctx), path...); execution.IsEmergencyStop(stopErr) {
			return execution.EffectGrant{}, stopErr
		}
		return execution.EffectGrant{}, err
	}
	// A stop can commit during the installation. A stop after this check contains the installed grant.
	return grant, p.checkStop(ctx, path...)
}

// executionBinding binds the last ID of the path to the root owner.
func (p *runtimeOwner) executionBinding(path []string, run string) execution.Binding {
	bound := execution.Binding{Target: p.targetRef(), Run: run, RootID: p.scope, ExecutionID: path[len(path)-1], Epoch: p.directory.stops.epoch}
	if len(path) > 1 {
		bound.ParentID = path[len(path)-2]
	}
	return bound
}

func (p *runtimeOwner) supervisorBoundaries(ctx context.Context, adapter execution.Adapter, bound execution.Binding) ([]string, error) {
	boundaries, err := adapterCall(ctx, p, adapter, execution.Control, p.supervision.Admission, func(ctx context.Context) ([]string, error) {
		return p.directory.stops.supervisor.Boundaries(ctx, bound)
	})
	boundaries = slices.Clone(boundaries)
	slices.Sort(boundaries)
	return slices.Compact(boundaries), err
}
