package conformance

import (
	"context"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend"
	portable "github.com/OpenRAE/rae/implementations/go/conformance"
	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
)

type unavailableMixedHarness struct {
	configuration *MixedConfiguration
	err           error
}

func (unavailableMixedHarness) EnvironmentDigest() string { return "" }
func (h unavailableMixedHarness) Composition(context.Context, MixedRequest) (*MixedConfiguration, error) {
	return h.configuration, h.err
}
func (unavailableMixedHarness) Control(context.Context, MixedRequest) (*MixedControlConfiguration, error) {
	return nil, nil //nolint:nilnil // Missing control configuration is an unsupported harness selection.
}

func TestMixedRecoveryCannotReplaceAnUnavailableConfiguration(t *testing.T) {
	runner, initErr := New("12.0.0")
	if initErr != nil {
		t.Fatal(initErr)
	}
	for _, failure := range []error{nil, errors.New("synthetic configuration outage")} {
		harness := unavailableMixedHarness{err: failure}
		m := newMixedMeasurement()
		healthy, err := runner.mixedBaseline(t.Context(), harness, MixedRequest{}, m)
		if healthy || (err != nil) != (failure != nil) || failure == nil && !m.unrealized {
			t.Fatal("missing configuration acquired a healthy baseline", err)
		}
		m = newMixedMeasurement()
		err = runner.mixedRestart(t.Context(), harness, MixedRequest{}, m)
		if (err != nil) != (failure != nil) || failure == nil && !m.unrealized {
			t.Fatal("missing configuration acquired a verified restart", err)
		}
	}
	reference := readMixedLiveReference(t)
	configuration := MixedConfiguration{Installation: control.MixedRuntimeInstallation{Backends: map[string]control.MixedBackendInstallation{"reference": {Binding: reference.Binding}}}}
	result, err := runner.driveMixedComposition(t.Context(), nil, mixedCaseDef{subject: mixedEdgeSubject}, MixedRequest{}, configuration, portable.Case{})
	if err != nil || result.Passed || len(result.Diagnostics) == 0 {
		t.Fatal("configuration without runtime authority supplied a passing case", err)
	}
}

func TestMixedCutAdoptionRequiresTheFreshPortableInstallation(t *testing.T) {
	runner, initErr := New("12.0.0")
	if initErr != nil {
		t.Fatal(initErr)
	}
	cases, _ := mixedSelection([]string{"edge-time-mapped-incomparable"})
	for _, variant := range []string{"unavailable", "missing-installation", "outage"} {
		t.Run(variant, func(t *testing.T) {
			checkFreshMixedInstallation(t, runner, cases[0], variant)
		})
	}
}

type refusedMixedBridge struct{ backend.MixedBridge }

func (refusedMixedBridge) CancelOperation(context.Context, binding.BackendOperationControlV1) (binding.BackendOperationResponseV1, error) {
	return binding.BackendOperationResponseV1{}, invalid()
}
func (refusedMixedBridge) ReconcileOperation(context.Context, binding.BackendOperationControlV1) (binding.BackendOperationResponseV1, error) {
	return binding.BackendOperationResponseV1{}, invalid()
}
func TestMixedCountersRetainRefusedControlCalls(t *testing.T) {
	counter := &mixedBridgeCounter{inner: refusedMixedBridge{}, counts: newCounts(), label: "bridge"}
	if _, err := counter.CancelOperation(t.Context(), binding.BackendOperationControlV1{}); err == nil {
		t.Fatal("cancel refusal was lost")
	}
	if _, err := counter.ReconcileOperation(t.Context(), binding.BackendOperationControlV1{}); err == nil {
		t.Fatal("reconciliation refusal was lost")
	}
	counts := counter.counts.snapshot()
	if counts["bridge.cancel_operation"] != 1 || counts["bridge.reconcile_operation"] != 1 {
		t.Fatal("refused provider calls were not counted")
	}
}

func checkFreshMixedInstallation(t *testing.T, runner *Runner, selected mixedCaseDef, variant string) {
	t.Helper()
	initial := &liveMixedHarness{test: t}
	request := MixedRequest{CaseID: selected.id, Subject: selected.subject, CollectionID: nonce()}
	configuration, err := initial.Composition(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	m := newMixedMeasurement()
	m.configuration = *configuration
	_, installation, _ := mixedProbedInstallation(*configuration, selected.subject)
	m.declaration = installation.Binding
	fresh := unavailableMixedHarness{}
	if variant == "missing-installation" {
		fresh.configuration = &MixedConfiguration{}
	}
	if variant == "outage" {
		fresh.err = errors.New("synthetic fresh-cut outage")
	}
	err = runner.mixedAdoptCut(t.Context(), fresh, selected, request, m)
	if (err != nil) != (variant == "outage") || variant != "outage" && !m.unrealized {
		t.Fatal("missing fresh portable installation established the requested cut", err)
	}
}
