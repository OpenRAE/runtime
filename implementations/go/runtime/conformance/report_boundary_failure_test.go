package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	portable "github.com/OpenRAE/rae/implementations/go/conformance"
	"github.com/OpenRAE/rae/implementations/go/contract/admission"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
)

type unavailableModularHarness struct{}

func (unavailableModularHarness) Cases(context.Context, Target) ([]ModularCase, error) {
	return nil, errors.New("synthetic harness outage")
}

func TestProbeReportsCannotReplaceMissingRuntimeEvidence(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = modularSupplied(t.Context(), Target{}, unavailableModularHarness{}, nil); err == nil {
		t.Fatal("unavailable harness supplied modular cases")
	}
	selected, err := modularRequired(ModularSelection{EffectKinds: []string{"inject"}}, []string{"inject"})
	if err != nil || !slices.Contains(selected, "effect:inject") || len(selected) < 2 {
		t.Fatal("default obligations or selected effect were lost", err)
	}
	cases, err := runner.modularObligationCases(t.Context(), Target{}, "duplicate", []ModularCase{{Name: "unrelated", Obligation: "other"}, {Name: "invalid-target", Obligation: "duplicate", Steps: []ModularStep{{Reopen: true}}}}, ModularSelection{StoreRoot: t.TempDir()}, nil)
	if err != nil || len(cases) != 1 || cases[0].Passed || cases[0].Name != "invalid-target" {
		t.Fatal("invalid target supplied modular proof", err)
	}
	if len(surfaceGaps(profileFullControlPlane, Target{})) != 3 {
		t.Fatal("missing runtime components were not disclosed")
	}
	if positivePlanFailure(realizationContext{}, "positive", "probe").Passed {
		t.Fatal("failed planning supplied a positive case")
	}
	fragments := fragmentBytes([]admission.Fragment{nil})
	if len(fragments) != 1 || fragments[0] != nil {
		t.Fatal("absent fragment acquired serialized authority")
	}
	if visible := visibleOpacity(pointMeasurement{}); len(visible) != 3 || visible[0] != nil || visible[1] != nil || visible[2] != nil {
		t.Fatal("missing observations became visible facts")
	}
	if mixedEffectCount(map[string]int{"provider.grant": 1, "provider.start_operation": 2, "provider.read_stage": 3, "metadata": 100}) != 6 {
		t.Fatal("effect count included unrelated metadata")
	}
}

func TestProbeCleanupAndHandoffRequireBoundedCompleteEvidence(t *testing.T) {
	measured := newModularMeasurement()
	measured.cleanup(t.Context(), func(context.Context) ([]string, error) { return []string{strings.Repeat("x", 8<<20)}, nil })
	if measured.cleanupVerified || !slices.Contains(measured.residual, cleanupUnverified) {
		t.Fatal("oversized residual reference acquired verified cleanup")
	}
	mixed := newMixedMeasurement()
	judgeMixedHandoff(mixedCaseDef{}, mixed, nil, nil)
	if !slices.Contains(mixed.failures, "handoff-not-attempted") {
		t.Fatal("missing transfer acquired handoff proof")
	}
	mixed = newMixedMeasurement()
	judgeMixedTransfer(mixed, mixedHandoffAttempt{before: map[string]any{"phase_revision": json.Number("0.5")}}, stateSucceeded, nil)
	if !slices.Contains(mixed.failures, "committed-phase-revision-missing") {
		t.Fatal("fractional phase revision acquired committed transfer proof")
	}
}

func TestMalformedTargetManifestAndSnapshotStayFailedCases(t *testing.T) {
	runner, err := New("12.0.0")
	if err != nil {
		t.Fatal(err)
	}
	var target Target
	if err = target.Manifest.ConfigurationRegistry.UnmarshalJSON([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	raw, _ := target.Manifest.ConfigurationRegistry.Value()
	raw[0] = '!'
	cases, _, err := runner.targetCases(t.Context(), target, profileProvisioningOnly, TargetOptions{})
	if err != nil || len(cases) != 1 || cases[0].Passed {
		t.Fatal("unreadable manifest supplied a passing target", err)
	}
	var snapshot binding.RuntimeSnapshotV1
	if err = snapshot.Metadata.UnmarshalJSON([]byte(`{"invalid":null}`)); err != nil {
		t.Fatal(err)
	}
	metadata, _ := snapshot.Metadata.Value()
	metadata["invalid"] = json.RawMessage(`{`)
	if _, err = runner.targetSnapshotCase(snapshot, false); err == nil {
		t.Fatal("unreadable snapshot supplied a target report")
	}
	var report portable.Report
	report.ContractVersions = map[string]string{"unadvertised": "version"}
	if err = target.Manifest.ConfigurationRegistry.UnmarshalJSON([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	targetDeclarationGaps(&report, target, profileFullControlPlane)
	if len(report.ContractGaps) == 0 || len(report.CapabilityGaps) == 0 {
		t.Fatal("missing contract and runtime declarations were hidden")
	}
}
