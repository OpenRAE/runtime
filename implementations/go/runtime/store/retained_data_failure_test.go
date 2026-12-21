package store

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestSnapshotStorageRejectsUnserializableRetainedValues(t *testing.T) {
	var snapshot binding.RuntimeSnapshotV1
	expectStoreError(t, snapshot.Metadata.UnmarshalJSON([]byte(`{"retained":null}`)), nil)
	metadata, _ := snapshot.Metadata.Value()
	metadata["retained"] = json.RawMessage(`{`)
	_, err := snapshotBytes(snapshot)
	expectStoreError(t, err, errBadSnapshot)
	_, err = splitSnapshot(snapshot)
	expectStoreError(t, err, errBadSnapshot)
	for _, raw := range []string{`[]`, `null`, `{"stream":null}`} {
		_, err = parseHistory(json.RawMessage(raw))
		expectStoreError(t, err, errBadSnapshot)
	}
	_, err = reconstructHistory(orchestrationHistory, nil, nil)
	expectStoreError(t, err, errCorruptStore)
	_, err = collectStream(orchestrationHistory, "workflow", historyMeasure{Length: 1}, map[string]json.RawMessage{"other": json.RawMessage(`{}`)})
	expectStoreError(t, err, errCorruptStore)
	meta := catalog{Revision: math.MaxInt64}
	_, err = writeSnapshot(t.Context(), nil, &meta, binding.RuntimeSnapshotV1{})
	expectStoreError(t, err, provider.ErrConflict)
	_, err = writeSnapshotChange(t.Context(), nil, &meta, storedSnapshot{}, snapshotChange{})
	expectStoreError(t, err, provider.ErrConflict)
	_, err = decodedRecord(cell{data: []byte(`{}`), hash: "invalid"}, "operation", catalog{})
	expectStoreError(t, err, errCorruptStore)
	expectStoreError(t, persistRecord(t.Context(), nil, catalog{}, nil), errScopeConflict)
}

func TestHistoryWritesRefuseUnavailableAndUnexpectedExistingRows(t *testing.T) {
	const workflow = "orchestration.workflow.flow"
	next := historyProjection{orchestrationHistory: {workflow: {json.RawMessage(`{"event":"fixture"}`)}}}
	rows := refusingReadCells{family: historyFamily}
	_, err := writeHistory(t.Context(), rows, historyIndex{}, next)
	expectStoreError(t, err, errFixtureRead)
	retained := &memoryTransaction{base: map[cellKey]cell{historyKey(orchestrationHistory, workflow, 0): sealTestRow(t, `{}`)}, changes: map[cellKey]cell{}}
	_, err = writeHistory(t.Context(), retained, historyIndex{}, next)
	expectStoreError(t, err, errCorruptStore)
	if len(retained.changes) != 0 {
		t.Fatal("an existing history row was overwritten")
	}
	retired := map[string]historyMeasure{workflow: {Length: 1}}
	failure := transactionFailureCells{failure: &transactionFailure{failAt: 1}}
	expectStoreError(t, deleteRetiredWorkflowStreams(t.Context(), failure, retired), errTransactionFixture)
	empty := &memoryTransaction{base: map[cellKey]cell{}, changes: map[cellKey]cell{}}
	expectStoreError(t, deleteRetiredWorkflowStreams(t.Context(), empty, retired), errCorruptStore)
	before := storedSnapshot{
		Streams:  historyIndex{orchestrationHistory: retired},
		Document: snapshotDocument{"entries": json.RawMessage(`{"orchestration.workflow.flow":{"domain":"orchestration","resource_type":"workflow"}}`)},
	}
	change := snapshotChange{document: snapshotDocument{"entries": json.RawMessage(`{}`)}, history: historyProjection{}}
	failure.failure.calls = 0
	meta := catalog{}
	_, err = writeSnapshotChange(t.Context(), failure, &meta, before, change)
	expectStoreError(t, err, errTransactionFixture)
	if meta.Revision != 0 {
		t.Fatal("a failed history retirement advanced the revision")
	}
}

func TestWorkflowRetirementRequiresWellFormedEntriesAndResults(t *testing.T) {
	retired := map[string]historyMeasure{"orchestration.workflow.flow": {Length: 1}}
	before := snapshotDocument{"entries": json.RawMessage(`{"orchestration.workflow.flow":{"domain":"orchestration","resource_type":"workflow"}}`)}
	for _, next := range []snapshotDocument{
		{"entries": json.RawMessage(`{}`), "orchestration_results": json.RawMessage(`[]`)},
		{"entries": json.RawMessage(`{}`), "orchestration_results": json.RawMessage(`{`)},
	} {
		if workflowsRemoved(before, next, retired) {
			t.Fatal("unreadable results granted a workflow history retirement")
		}
	}
	for _, entry := range []string{`true`, `{"domain":"evaluation","resource_type":"workflow"}`} {
		bad := snapshotDocument{"entries": json.RawMessage(`{"orchestration.workflow.flow":` + entry + `}`)}
		if workflowsRemoved(bad, snapshotDocument{"entries": json.RawMessage(`{}`)}, retired) {
			t.Fatal("an unrelated entry granted a workflow history retirement")
		}
	}
}

func TestCredentialProjectionRefusesUnreadablePayloads(t *testing.T) {
	broken := json.RawMessage(`{`)
	for _, input := range []struct {
		entry, before map[string]any
		after         any
	}{
		{entry: map[string]any{}, before: map[string]any{"invalid": broken}},
		{entry: map[string]any{}, before: map[string]any{}, after: broken},
		{entry: map[string]any{"invalid": broken}, before: map[string]any{}, after: map[string]any{"changed": true}},
	} {
		projected, err := replaceProtectedPayload(input.entry, input.before, input.after)
		if projected != nil {
			t.Fatal("an unreadable payload acquired a credential-free projection")
		}
		expectStoreError(t, err, errBadSnapshot)
	}
	for _, input := range []string{`{`, `{"resource_type":"account-placement","payload":{"spec":{"credential_bindings":[true]}}}`} {
		_, err := projectAccountEntry(json.RawMessage(input))
		expectStoreError(t, err, errBadSnapshot)
	}
	projected, err := projectAccountEntry(json.RawMessage(`{"resource_type":"account-placement","payload":{"spec":{}}}`))
	if err != nil || projected != nil {
		t.Fatalf("an entry without credential bindings was rewritten: %v", err)
	}
}
