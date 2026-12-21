package experiment

import (
	"context"
	"io"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

func TestRecordOwnersRefuseUnreadableStudyRunAndManifestCarriers(t *testing.T) {
	c := runtimeCoordinator(t, newRuntime(t, &testHost{}, &testJournal{}))
	source := recordSourceFixture(t, c, recordReferences(t).Cases[3])
	var run binding.ExperimentRunV1
	corruptBoundaryField(t, &run.Traceability)
	var study binding.ExperimentStudyV1
	corruptBoundaryField(t, &study.AnalysisPlan)
	reader := evidenceProvider(func(context.Context, binding.ExperimentRunV1) (EvidenceInputs, error) {
		t.Fatal("unreadable run reached evidence reader")
		return EvidenceInputs{}, nil
	})
	for name, call := range map[string]func() error{
		"evidence reader input": func() error { _, _, err := c.openEvidence(t.Context(), source, run, reader); return err },
		"study definition":      func() error { _, err := c.authoredStudy(study); return err },
		"study model":           func() error { return (&studyValidation{bundle: RecordBundle{Study: &study}}).studyModels(nil) },
		"study run": func() error {
			return addStudyRun(map[string]any{}, RecordBundle{Runs: []binding.ExperimentRunV1{run}}, 0)
		},
		"publication run": func() error { return new(recordPublication).addRun(run, termPassed, nil) },
		"assigned slot":   func() error { _, err := c.assignedSlot(t.Context(), nil); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil {
				t.Fatal("unreadable retained carrier supplied record authority")
			}
		})
	}
	if (recordContext{processor: []byte(`{`)}).ProcessorManifestDigest() != "" || (recordContext{backend: []byte(`{`)}).BackendManifestDigest() != "" {
		t.Fatal("unreadable apparatus acquired a manifest digest")
	}
	corruptBoundaryField(t, &c.options.Inputs.Task.ApparatusConstraints)
	if _, err := c.recordContext(source); err == nil {
		t.Fatal("unreadable task supplied record authority")
	}
	c.options.Inputs.Task = binding.ExperimentTaskV1{}
	corruptBoundaryField(t, &source.Plan.ReplacementPolicy)
	if _, err := c.recordContext(source); err == nil {
		t.Fatal("unreadable plan supplied record authority")
	}
	inputs := c.options.Inputs
	inputs.Plan = source.Plan
	if _, err := assignedInputs(nil, inputs); err == nil {
		t.Fatal("unreadable original plan supplied an assigned input")
	}
	if err := closeReaders(t.Context(), []io.Closer{nil}); err != nil {
		t.Fatal("absent optional reader became a close failure", err)
	}
}

func TestRecordPublicationRejectsConflictingVersionsAndMissingOperationStatus(t *testing.T) {
	c := runtimeCoordinator(t, newRuntime(t, &testHost{}, &testJournal{}))
	var run binding.ExperimentRunV1
	if err := convert(map[string]any{termRunID: "run", "run_version": "version"}, &run); err != nil {
		t.Fatal(err)
	}
	prior := map[string]any{termRunID: "run", "run_version": "version", "changed": true}
	publication := &recordPublication{coordinator: c, versions: map[string]any{versionKey(termRun, prior): prior}, byVersion: map[string]map[string]any{}}
	if err := publication.addRun(run, termPassed, nil); err == nil {
		t.Fatal("changed content reused an existing version")
	}
	if err := publication.currentRun(RecordBundle{Runs: []binding.ExperimentRunV1{run}, ValidationRecords: []binding.ExperimentRunV1{run}}, 0); err == nil {
		t.Fatal("changed validation run replaced a frozen version")
	}
	var receipt binding.OperationReceiptV1
	if err := receipt.OperationId.UnmarshalJSON([]byte(`"operation"`)); err != nil {
		t.Fatal(err)
	}
	source := RecordSource{OperationReceipts: []binding.OperationReceiptV1{receipt}, OperationRefs: map[string][]string{"attempt": {"operation"}}}
	if _, err := assignedOperations(source, "attempt"); err == nil {
		t.Fatal("missing operation status supplied an assigned outcome")
	}
	if operations, err := assignedOperations(source, "unrelated"); err != nil || len(operations) != 0 {
		t.Fatal("unreferenced operation entered an assigned outcome", err)
	}
	facts, _ := assignedFacts(recordSourceFixture(t, c, recordReferences(t).Cases[3]).Observations, "unrelated")
	if len(facts) != 0 {
		t.Fatal("foreign attempt observations entered assigned facts")
	}
}

func TestSelectedRecordManifestMustRemainReadableAtProjection(t *testing.T) {
	c := runtimeCoordinator(t, newRuntime(t, &testHost{}, &testJournal{}))
	owner, err := experimentOwner()
	if err != nil {
		t.Fatal(err)
	}
	for key, manifest := range c.options.Inputs.ApparatusManifests {
		if manifest.Processor == nil {
			continue
		}
		ref := map[string]any{"subject_ref": map[string]any{"ref_id": key.ComponentName, termRefVersion: key.ComponentVersion}, termRefVersion: key.ManifestVersion}
		corruptBoundaryField(t, &manifest.Processor.ConfigurationRegistry)
		if _, err = c.selectedRecordManifest(owner, ref, key.ComponentKind); err == nil {
			t.Fatal("unreadable selected manifest acquired a record projection")
		}
		c.options.Inputs.ApparatusManifests[key] = admission.ApparatusManifest{Processor: &binding.ProcessorManifestV2{}}
		if _, err = c.selectedRecordManifest(owner, ref, key.ComponentKind); err == nil {
			t.Fatal("incomplete selected manifest acquired a record projection")
		}
		return
	}
	t.Fatal("fixture did not supply a processor manifest")
}
