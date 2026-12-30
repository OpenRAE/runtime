package control

import (
	"context"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/base/digest"
	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

var errAdmissionProbe = errors.New("fixture claim refused")

// admissionProbeStore records if the run directory is locked when an admission
// reads or claims. It refuses each claim and records its options.
type admissionProbeStore struct {
	provider.AtomicStore

	directory             *runDirectory
	stopLocked, runLocked []bool
	stopped               bool
	stopErr               error
	claims                []provider.ClaimOptions
}

func (s *admissionProbeStore) locked() bool {
	if s.directory.gate.TryLock() {
		s.directory.gate.Unlock()
		return false
	}
	return true
}

func (s *admissionProbeStore) EffectAdmissionStopped(ctx context.Context) (bool, error) {
	if s.directory == nil {
		return s.AtomicStore.EffectAdmissionStopped(ctx)
	}
	s.stopLocked = append(s.stopLocked, s.locked())
	return s.stopped, s.stopErr
}

//nolint:ireturn // Store records use the provider-owned sealed interface.
func (s *admissionProbeStore) ClaimRecord(ctx context.Context, record provider.OperationRecord, options provider.ClaimOptions) (provider.OperationRecord, error) {
	if s.directory == nil {
		return s.AtomicStore.ClaimRecord(ctx, record, options)
	}
	s.runLocked, s.claims = append(s.runLocked, s.locked()), append(s.claims, options)
	return nil, errAdmissionProbe
}

type admissionOperator struct{}

func (admissionOperator) ActorRef() string  { return "operator" }
func (admissionOperator) ScopeRef() string  { return "role:operator" }
func (admissionOperator) TargetRef() string { return "target:stub" }

type admissionAuthority struct{}

func (admissionAuthority) Authorize(context.Context, Identity, string, string) error { return nil }

type admissionProbe struct {
	root, run           *runtimeOwner
	rootStore, runStore *admissionProbeStore
	record              provider.OperationRecord
}

func newAdmissionProbe(t *testing.T) *admissionProbe {
	t.Helper()
	probe := &admissionProbe{rootStore: &admissionProbeStore{AtomicStore: store.NewMemory()}, runStore: &admissionProbeStore{AtomicStore: store.NewMemory()}}
	var err error
	probe.root, err = newRuntimeOwner(t.Context(), &runtimeTarget{name: "stub"},
		Options{Profile: profile.P0, Store: probe.rootStore, Authority: admissionAuthority{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		probe.rootStore.directory, probe.runStore.directory = nil, nil
		if closeErr := probe.root.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	probe.run, err = probe.root.openScopedRun(t.Context(), admissionOperator{}, Options{RunScope: "run:delivery", Store: probe.runStore})
	if err != nil {
		t.Fatal(err)
	}
	commitment := digest.SHA256([]byte("delivery tool crossing"))
	probe.record, err = makeClaim(operationClaim{scope: provider.OperationAdmissionContext{
		ActorID: "operator", AuthorizationScope: []string{"role:operator"}, OperationKind: "participant-crossing",
		TargetScope: probe.run.targetRef(), RunScope: probe.run.scope, RequestCommitment: commitment,
	}, domain: participantDomain, fingerprint: commitment}, operationID(), "2026-01-01T00:00:00Z", stateRunning)
	if err != nil {
		t.Fatal(err)
	}
	probe.rootStore.directory, probe.runStore.directory = probe.root.directory, probe.root.directory
	return probe
}

func (probe *admissionProbe) admit(ctx context.Context) error {
	port := &deliveryToolPort{owner: probe.run}
	return port.commitAdmissionCrossing(ctx, provider.SnapshotState{}, CrossingCut{
		Intent: CrossingIntent{ParticipantAddress: "participant.agent"}, Identity: admissionOperator{}, Record: probe.record,
	})
}

// The root store reports the admission stop before the directory check, and the
// run store receives the claim after it. Both must see the locked directory.
func TestRegressionDeliveryToolAdmissionLocksTheRunDirectory(t *testing.T) {
	probe := newAdmissionProbe(t)
	if err := probe.admit(t.Context()); !errors.Is(err, errAdmissionProbe) {
		t.Fatalf("the admission did not reach the claim: %v", err)
	}
	if locked := probe.rootStore.stopLocked; len(locked) != 1 || !locked[0] {
		t.Errorf("the admission check saw the directory lock states %v", locked)
	}
	if locked := probe.runStore.runLocked; len(locked) != 1 || !locked[0] {
		t.Errorf("the claim saw the directory lock states %v", locked)
	}
	if probe.rootStore.locked() {
		t.Error("the refused admission kept the directory locked")
	}
}
