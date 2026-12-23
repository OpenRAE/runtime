package store

import (
	"context"
	"crypto/rand"
	"math"
	"regexp"
	"slices"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/digest"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

const (
	stopFamily     = "stop"
	stopFormat     = 1
	maxStopMembers = 64
)

var (
	_ provider.StopStore = (*ledger)(nil)

	requestDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// stopIndex binds the stop cells to the catalog of the root ledger.
type stopIndex struct {
	Format    int    `json:"format"`
	Journal   string `json:"journal"`
	Position  int64  `json:"position"`
	Entries   int64  `json:"entries"`
	Protected bool   `json:"protected"`
}

// stopEntry retains the ancestry, coverage and stop of one execution.
type stopEntry struct {
	Execution  execution.Binding           `json:"execution"`
	Ancestors  []string                    `json:"ancestors"`
	Boundaries []string                    `json:"boundaries"`
	Attempts   int64                       `json:"attempts"`
	Stop       *provider.StopRecord        `json:"stop,omitempty"`
	Evidence   []execution.StopObservation `json:"evidence,omitempty"`
}

func stopKey(executionID string) cellKey {
	return cellKey{stopFamily, digest.SHA256([]byte(executionID))}
}

func validStopIndex(index *stopIndex) error {
	switch {
	case index == nil:
		return nil
	case index.Format != stopFormat:
		return errUnsupportedFormat
	case !validStopText(index.Journal) || index.Position < 1 || index.Entries < 1:
		return errCorruptStore
	}
	return nil
}

// next gives the index of the next journal write.
func (i stopIndex) next() (stopIndex, error) {
	if i.Position == math.MaxInt64 {
		return stopIndex{}, provider.ErrConflict
	}
	i.Position++
	return i, nil
}

func validStopText(text string) bool { return text != "" && safeAuditText(text) }

func validStopSet(values []string) bool {
	return len(values) <= maxStopMembers && !slices.ContainsFunc(values, func(v string) bool { return !validStopText(v) })
}

func sortedStopSet(values []string) bool {
	return validStopSet(values) && slices.IsSorted(values) && len(slices.Compact(slices.Clone(values))) == len(values)
}

// stopChange collects the writes of one journal transaction.
type stopChange struct {
	rows  cells
	meta  *catalog
	index stopIndex
}

func beginStopChange(rows cells, meta *catalog) (*stopChange, error) {
	change := &stopChange{rows: rows, meta: meta, index: stopIndex{Format: stopFormat, Journal: rand.Text()}}
	if meta.Stops != nil {
		change.index = *meta.Stops
	}
	var err error
	if change.index, err = change.index.next(); err != nil {
		return nil, err
	}
	return change, nil
}

func (c *stopChange) finish(ctx context.Context) error {
	c.meta.Stops = &c.index
	return writeCatalog(ctx, c.rows, *c.meta)
}

func readStop(ctx context.Context, rows cells, id string) (*stopEntry, error) {
	var entry stopEntry
	found, err := readValue(ctx, rows, stopKey(id), &entry)
	if err != nil || !found {
		return nil, err
	}
	if entry.Execution.ExecutionID != id {
		return nil, errCorruptStore
	}
	return &entry, nil
}

// stopPath gives the execution path from the root and checks its shape.
func stopPath(meta catalog, bound execution.Binding, ancestors []string) ([]string, bool) {
	path := append(slices.Clone(ancestors), bound.ExecutionID)
	parent := ""
	if len(ancestors) > 0 {
		parent = ancestors[len(ancestors)-1]
	}
	distinct := slices.Compact(slices.Sorted(slices.Values(path)))
	return path, bound.Target == meta.Target && bound.RootID == meta.Run && path[0] == meta.Run && bound.ParentID == parent &&
		slices.Contains(path, bound.Run) && len(ancestors) <= maxStopMembers && len(distinct) == len(path) &&
		!slices.ContainsFunc(path, func(id string) bool { return !validStopText(id) })
}

// entries reads each entry of the path and creates the absent ones.
func (c *stopChange) entries(ctx context.Context, bound execution.Binding, ancestors []string) ([]*stopEntry, error) {
	path, valid := stopPath(*c.meta, bound, ancestors)
	if !valid {
		return nil, provider.ErrConflict
	}
	run := slices.Index(path, bound.Run)
	out := make([]*stopEntry, len(path))
	for i, id := range path {
		entry, err := readStop(ctx, c.rows, id)
		if err != nil {
			return nil, err
		}
		scope := bound.RootID
		if i >= run {
			scope = bound.Run
		}
		if entry == nil {
			expected := execution.Binding{Target: bound.Target, Run: scope, RootID: bound.RootID, ExecutionID: id}
			if i > 0 {
				expected.ParentID = path[i-1]
			}
			entry = &stopEntry{Execution: expected, Ancestors: append([]string{}, path[:i]...), Boundaries: []string{}}
			c.index.Entries++
		} else if !slices.Equal(entry.Ancestors, path[:i]) || entry.Execution.Run != scope {
			return nil, provider.ErrConflict
		}
		out[i] = entry
	}
	return out, nil
}

// save writes each entry with the additional boundaries.
func (c *stopChange) save(ctx context.Context, entries []*stopEntry, boundaries []string) error {
	for _, entry := range entries {
		entry.Boundaries = append(entry.Boundaries, boundaries...)
		slices.Sort(entry.Boundaries)
		entry.Boundaries = slices.Compact(entry.Boundaries)
		if !validStopSet(entry.Boundaries) {
			return provider.ErrConflict
		}
		if err := putValue(ctx, c.rows, stopKey(entry.Execution.ExecutionID), entry); err != nil {
			return err
		}
	}
	return nil
}

func stopTime(value time.Time) time.Time { return value.Round(0).UTC() }

func (s *ledger) GrantEffect(ctx context.Context, admission provider.EffectAdmission) (execution.EffectGrant, error) {
	grant := admission.Grant
	grant.Ancestors = slices.Clone(grant.Ancestors)
	if !validStopText(grant.GrantID) || !requestDigest.MatchString(grant.RequestDigest) || grant.Deadline.IsZero() ||
		len(admission.Boundaries) == 0 || !validStopSet(admission.Boundaries) {
		return execution.EffectGrant{}, provider.ErrConflict
	}
	err := s.withState(ctx, func(rows cells, meta catalog) error {
		if grant.Binding.Epoch < 1 || grant.Binding.Epoch != meta.Generation {
			return provider.ErrConflict
		}
		change, err := beginStopChange(rows, &meta)
		if err != nil {
			return err
		}
		entries, err := change.entries(ctx, grant.Binding, grant.Ancestors)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(entries, func(entry *stopEntry) bool { return entry.Stop != nil }) {
			return execution.ErrEmergencyStop
		}
		target := entries[len(entries)-1]
		target.Attempts++
		grant.Attempt = target.Attempts
		grant.Binding.JournalID, grant.Binding.Position = change.index.Journal, change.index.Position
		target.Execution.JournalID, target.Execution.Position, target.Execution.Epoch = grant.Binding.JournalID, grant.Binding.Position, grant.Binding.Epoch
		change.index.Protected = true
		if err := change.save(ctx, entries, admission.Boundaries); err != nil {
			return err
		}
		return change.finish(ctx)
	})
	if err != nil {
		return execution.EffectGrant{}, err
	}
	return grant, nil
}

func (s *ledger) CommitStop(ctx context.Context, admission provider.StopAdmission) (provider.StopRecord, error) {
	record := admission.Record
	record.Scopes, record.RecordedAt = slices.Clone(record.Scopes), stopTime(record.RecordedAt)
	if !validStopRecord(record) || !validStopSet(admission.Boundaries) {
		return provider.StopRecord{}, provider.ErrConflict
	}
	err := s.withState(ctx, func(rows cells, meta catalog) error {
		change, err := beginStopChange(rows, &meta)
		if err != nil {
			return err
		}
		entries, err := change.entries(ctx, record.Command.Binding, admission.Ancestors)
		if err != nil {
			return err
		}
		repeated, err := repeatedStop(entries[len(entries)-1].Stop, record)
		if err != nil {
			return err
		}
		if repeated {
			record, err = change.repeat(ctx, entries, admission.Boundaries)
			return err
		}
		record, err = change.stop(ctx, entries, record, admission)
		return err
	})
	if err != nil {
		return provider.StopRecord{}, err
	}
	record.Scopes = slices.Clone(record.Scopes)
	return record, nil
}

// stop retains a new stop of the last entry and removes the evidence of its previous stop.
func (c *stopChange) stop(ctx context.Context, entries []*stopEntry, record provider.StopRecord, admission provider.StopAdmission) (provider.StopRecord, error) {
	bound := &record.Command.Binding
	bound.JournalID, bound.Position, bound.Epoch = c.index.Journal, c.index.Position, c.meta.Generation
	target := entries[len(entries)-1]
	target.Stop, target.Evidence = &record, nil
	if err := c.save(ctx, entries, admission.Boundaries); err != nil {
		return record, err
	}
	if err := appendAudit(ctx, c.rows, c.meta, admission.Audit); err != nil {
		return record, err
	}
	return record, c.finish(ctx)
}

// repeat keeps the retained stop and adds only new boundaries.
func (c *stopChange) repeat(ctx context.Context, entries []*stopEntry, boundaries []string) (provider.StopRecord, error) {
	target := entries[len(entries)-1]
	if !slices.ContainsFunc(boundaries, func(b string) bool { return !slices.Contains(target.Boundaries, b) }) {
		return *target.Stop, nil
	}
	if err := c.save(ctx, entries, boundaries); err != nil {
		return *target.Stop, err
	}
	return *target.Stop, c.finish(ctx)
}

func validStopRecord(record provider.StopRecord) bool {
	command := record.Command
	return command.Boundary == "" && command.Cause == execution.EmergencyStop && command.Revision > 0 && validStopText(command.StopID) &&
		validStopText(record.ActorID) && len(record.Scopes) > 0 && sortedStopSet(record.Scopes) && !record.RecordedAt.IsZero()
}

// repeatedStop reports an exact retry and refuses an old revision or a reused identity.
func repeatedStop(current *provider.StopRecord, next provider.StopRecord) (bool, error) {
	if current == nil {
		return false, nil
	}
	sameID, sameRevision := current.Command.StopID == next.Command.StopID, current.Command.Revision == next.Command.Revision
	if sameID && sameRevision && current.ActorID == next.ActorID && slices.Equal(current.Scopes, next.Scopes) {
		return true, nil
	}
	if sameID || next.Command.Revision <= current.Command.Revision {
		return false, provider.ErrConflict
	}
	return false, nil
}

func (s *ledger) CommitStopEvidence(ctx context.Context, observation execution.StopObservation) error {
	observation.ObservedAt, observation.ExpiresAt = stopTime(observation.ObservedAt), stopTime(observation.ExpiresAt)
	return s.withState(ctx, func(rows cells, meta catalog) error {
		entry, err := readStop(ctx, rows, observation.Command.Binding.ExecutionID)
		if err != nil {
			return err
		}
		if entry == nil || entry.Stop == nil || meta.Stops == nil {
			return provider.ErrConflict
		}
		expected := entry.Stop.Command
		expected.Binding.Epoch, expected.Boundary = meta.Generation, observation.Command.Boundary
		if observation.Command != expected || observation.Sequence < 1 || !slices.Contains(entry.Boundaries, expected.Boundary) ||
			!observation.ExpiresAt.After(observation.ObservedAt) {
			return provider.ErrConflict
		}
		place := slices.IndexFunc(entry.Evidence, func(o execution.StopObservation) bool { return o.Command.Boundary == expected.Boundary })
		switch {
		case place < 0:
			entry.Evidence = append(entry.Evidence, observation)
		case entry.Evidence[place].Command == expected && entry.Evidence[place].Sequence >= observation.Sequence:
			return provider.ErrConflict
		default:
			entry.Evidence[place] = observation
		}
		change, err := beginStopChange(rows, &meta)
		if err != nil {
			return err
		}
		if err := change.save(ctx, []*stopEntry{entry}, nil); err != nil {
			return err
		}
		return change.finish(ctx)
	})
}

func (s *ledger) LoadStop(ctx context.Context, executionID string) (provider.StopView, error) {
	var view provider.StopView
	err := s.withState(ctx, func(rows cells, meta catalog) error {
		view.Epoch = meta.Generation
		if meta.Stops == nil {
			return nil
		}
		view.JournalID, view.Position, view.Protected = meta.Stops.Journal, meta.Stops.Position, meta.Stops.Protected
		entry, err := readStop(ctx, rows, executionID)
		if err != nil || entry == nil {
			return err
		}
		view.Execution, view.Ancestors, view.Boundaries = entry.Execution, entry.Ancestors, entry.Boundaries
		view.Stop, view.Evidence = entry.Stop, entry.Evidence
		return nil
	})
	if err != nil {
		return provider.StopView{}, err
	}
	return view, nil
}

func (s *ledger) ExecutionStopped(ctx context.Context, executionIDs []string) (bool, error) {
	stopped := false
	err := s.withState(ctx, func(rows cells, meta catalog) error {
		if meta.Stops == nil {
			return nil
		}
		for _, id := range executionIDs {
			entry, err := readStop(ctx, rows, id)
			if err != nil {
				return err
			}
			if entry != nil && entry.Stop != nil {
				stopped = true
				return nil
			}
		}
		return nil
	})
	return stopped, err
}

func (s *ledger) LoadStopRecords(ctx context.Context) ([]provider.StopRecord, error) {
	records := make([]provider.StopRecord, 0)
	err := s.withState(ctx, func(rows cells, _ catalog) error {
		return rows.scan(ctx, stopFamily, func(_ string, value cell) error {
			var entry stopEntry
			if err := decodeValue(value, &entry); err != nil {
				return err
			}
			if entry.Stop != nil {
				records = append(records, *entry.Stop)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// validateStops checks each stop cell against the index and its retained parent.
func validateStops(ctx context.Context, rows cells, meta catalog) error {
	entries := make(map[string]stopEntry)
	if err := rows.scan(ctx, stopFamily, func(id string, value cell) error {
		var entry stopEntry
		if err := decodeValue(value, &entry); err != nil {
			return err
		}
		if meta.Stops == nil || id != stopKey(entry.Execution.ExecutionID).id || !validStopEntry(meta, entry) {
			return errCorruptStore
		}
		entries[entry.Execution.ExecutionID] = entry
		return nil
	}); err != nil {
		return err
	}
	if meta.Stops != nil && meta.Stops.Entries != int64(len(entries)) {
		return errCorruptStore
	}
	for _, entry := range entries {
		depth := len(entry.Ancestors)
		if depth == 0 {
			continue
		}
		parent, found := entries[entry.Execution.ParentID]
		if !found || !slices.Equal(parent.Ancestors, entry.Ancestors[:depth-1]) ||
			slices.ContainsFunc(entry.Boundaries, func(b string) bool { return !slices.Contains(parent.Boundaries, b) }) {
			return errCorruptStore
		}
	}
	return nil
}

func validStopEntry(meta catalog, entry stopEntry) bool {
	bound := entry.Execution
	if _, valid := stopPath(meta, bound, entry.Ancestors); !valid || !sortedStopSet(entry.Boundaries) || entry.Attempts < 0 ||
		bound.Position < 0 || bound.Position > meta.Stops.Position || bound.Epoch < 0 || bound.Epoch > meta.Generation ||
		(entry.Attempts > 0) != (bound.JournalID == meta.Stops.Journal) || entry.Attempts > 0 && !meta.Stops.Protected {
		return false
	}
	if entry.Stop == nil {
		return len(entry.Evidence) == 0
	}
	command := entry.Stop.Command
	expected := bound
	expected.JournalID, expected.Epoch, expected.Position = meta.Stops.Journal, command.Binding.Epoch, command.Binding.Position
	if !validStopRecord(*entry.Stop) || command.Binding != expected || expected.Epoch < 0 || expected.Epoch > meta.Generation ||
		expected.Position < 1 || expected.Position > meta.Stops.Position {
		return false
	}
	seen := make(map[string]bool)
	for _, observation := range entry.Evidence {
		boundary := observation.Command.Boundary
		command.Boundary, command.Binding.Epoch = boundary, observation.Command.Binding.Epoch
		if observation.Command != command || command.Binding.Epoch > meta.Generation || observation.Sequence < 1 || seen[boundary] ||
			!slices.Contains(entry.Boundaries, boundary) || !observation.ExpiresAt.After(observation.ObservedAt) {
			return false
		}
		seen[boundary] = true
	}
	return true
}

// checkStopCurrency refuses a replacement that loses a stop position of the previous ledger.
func checkStopCurrency(ctx context.Context, previous, next storage) error {
	var current, proposed *stopIndex
	for _, read := range []struct {
		source storage
		index  **stopIndex
	}{{previous, &current}, {next, &proposed}} {
		if err := read.source.transact(ctx, func(rows cells) error {
			meta, _, err := readCatalog(ctx, rows)
			*read.index = meta.Stops
			return err
		}); err != nil {
			return err
		}
	}
	if current != nil && (proposed == nil || proposed.Journal != current.Journal || proposed.Position < current.Position) {
		return provider.ErrConflict
	}
	return nil
}
