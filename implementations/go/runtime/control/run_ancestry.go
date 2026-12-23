package control

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const runAncestryVersion = "runtime-run-ancestry/v1"

// runAncestryRecord binds the ledger of a run to the root owner that keeps its stops.
// The root ledger has a record of its own identity.
type runAncestryRecord struct {
	Version   string `json:"schema_version"`
	RunScope  string `json:"run_scope"`
	RootScope string `json:"root_scope"`
	RootID    string `json:"root_id"`
	ParentID  string `json:"parent_id"`
}

var errAncestryRefused = errors.New("the ledger belongs to a different root")

func ancestryRefused(cause error) error {
	return fault.New(fault.Conflict, "runtime-run-ancestry-refused", errors.Join(errAncestryRefused, cause))
}

func (p *runtimeOwner) loadAncestry(ctx context.Context) (*runAncestryRecord, error) {
	rows, err := storeCall(ctx, p, p.store.LoadRuntimeDecisions)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row == nil {
			return nil, provider.ErrConflict
		}
		if row.SchemaVersion() != runAncestryVersion {
			continue
		}
		var record runAncestryRecord
		if json.Unmarshal(row.JSON(), &record) != nil || record.RunScope != p.scope {
			return nil, provider.ErrConflict
		}
		return &record, nil
	}
	return nil, nil //nolint:nilnil // A ledger from an earlier version has no ancestry record.
}

func (p *runtimeOwner) claimAncestry(ctx context.Context, record runAncestryRecord) error {
	decision, err := runtimeDecisionFrom(record)
	if err != nil {
		return err
	}
	return p.claimRuntimeDecision(ctx, decision)
}

// rootIdentity gives the identity that the root ledger retains for its mounted runs.
// It is empty if the root has no stop journal.
func (p *runtimeOwner) rootIdentity(ctx context.Context) (string, error) {
	if p.directory.stops == nil {
		return "", nil
	}
	record, err := p.loadAncestry(ctx)
	if err != nil {
		return "", err
	}
	if record == nil {
		record = &runAncestryRecord{runAncestryVersion, p.scope, p.scope, "root:" + rand.Text(), ""}
		if err = p.claimAncestry(ctx, *record); err != nil {
			return "", err
		}
	}
	return record.RootID, nil
}

// admitExecutions checks the ancestry of this ledger and then the stops that cover it.
func (p *runtimeOwner) admitExecutions(ctx context.Context) error {
	if err := p.admitAncestry(ctx); err != nil {
		return err
	}
	return p.admitStops(ctx)
}

// admitAncestry checks the ledger and retains the ancestry of a mounted run.
func (p *runtimeOwner) admitAncestry(ctx context.Context) error {
	retained, err := p.checkAncestry(ctx)
	if err != nil || retained || p.directory.root == p || p.rootID == "" {
		return err
	}
	if err = p.claimAncestry(ctx, p.mountedAncestry()); err != nil {
		return ancestryRefused(err)
	}
	return nil
}

// probeAncestry checks a ledger with a stop journal before the root reserves its mount.
func (p *runtimeOwner) probeAncestry(ctx context.Context) error {
	if _, supported := p.store.(provider.StopStore); !supported || p.retired.Load() {
		return nil
	}
	if err := p.admitLedger(ctx); err != nil {
		return err
	}
	_, err := p.checkAncestry(ctx)
	return err
}

func (p *runtimeOwner) mountedAncestry() runAncestryRecord {
	return runAncestryRecord{runAncestryVersion, p.scope, p.directory.root.scope, p.rootID, p.parentID}
}

// checkAncestry prevents the loss of a stop when a ledger opens under a different owner.
// It writes nothing and reports whether the ledger already has an ancestry record.
func (p *runtimeOwner) checkAncestry(ctx context.Context) (bool, error) {
	record, err := p.loadAncestry(ctx)
	if err != nil {
		return false, err
	}
	if p.directory.root == p {
		if record != nil && record.RootScope != p.scope {
			return false, ancestryRefused(nil)
		}
		return record != nil, nil
	}
	if record != nil {
		if *record != p.mountedAncestry() {
			return false, ancestryRefused(nil)
		}
		return true, nil
	}
	// The own journal shows that this ledger was an independent root. This applies also if the new root has no journal.
	journal, supported := p.store.(provider.StopStore)
	if !supported {
		return false, nil
	}
	view, err := storeCall(ctx, p, func(ctx context.Context) (provider.StopView, error) { return journal.LoadStop(ctx, p.scope) })
	if err != nil {
		return false, err
	}
	if view.JournalID != "" {
		return false, ancestryRefused(nil)
	}
	return false, nil
}
