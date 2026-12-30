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

// admissionProbeStore records if the run directory is locked when an admission reads or claims.
type admissionProbeStore struct {
	provider.AtomicStore

	directory             *runDirectory
	stopLocked, runLocked []bool
}

func (s *admissionProbeStore) locked() bool {
	if s.directory.gate.TryLock() {
		s.directory.gate.Unlock()
		return false
	}
	return true
}

func (s *admissionProbeStore) EffectAdmissionStopped(ctx context.Context) (bool, error) {
	if s.directory != nil {
		s.stopLocked = append(s.stopLocked, s.locked())
	}
	return s.AtomicStore.EffectAdmissionStopped(ctx)
}

//nolint:ireturn // Store records use the provider-owned sealed interface.
func (s *admissionProbeStore) ClaimRecord(ctx context.Context, record provider.OperationRecord, options provider.ClaimOptions) (provider.OperationRecord, error) {
	if s.directory == nil {
		return s.AtomicStore.ClaimRecord(ctx, record, options)
	}
	s.runLocked = append(s.runLocked, s.locked())
	return nil, errAdmissionProbe
}

type admissionOperator struct{}

func (admissionOperator) ActorRef() string  { return "operator" }
func (admissionOperator) ScopeRef() string  { return "role:operator" }
func (admissionOperator) TargetRef() string { return "target:stub" }

type admissionAuthority struct{}

func (admissionAuthority) Authorize(context.Context, Identity, string, string) error { return nil }

// The root store reports the admission stop before the directory check, and the
// run store receives the claim after it. Both must see the locked directory.
func TestRegressionDeliveryToolAdmissionLocksTheRunDirectory(t *testing.T) {
	rootStore := &admissionProbeStore{AtomicStore: store.NewMemory()}
	root, err := newRuntimeOwner(t.Context(), &runtimeTarget{name: "stub"}, Options{Profile: profile.P0, Store: rootStore, Authority: admissionAuthority{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := root.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	runStore := &admissionProbeStore{AtomicStore: store.NewMemory()}
	run, err := root.openScopedRun(t.Context(), admissionOperator{}, Options{RunScope: "run:delivery", Store: runStore})
	if err != nil {
		t.Fatal(err)
	}
	commitment := digest.SHA256([]byte("delivery tool crossing"))
	record, err := makeClaim(operationClaim{scope: provider.OperationAdmissionContext{
		ActorID: "operator", AuthorizationScope: []string{"role:operator"}, OperationKind: "participant-crossing",
		TargetScope: run.targetRef(), RunScope: run.scope, RequestCommitment: commitment,
	}, domain: participantDomain, fingerprint: commitment}, operationID(), "2026-01-01T00:00:00Z", stateRunning)
	if err != nil {
		t.Fatal(err)
	}

	rootStore.directory, runStore.directory = root.directory, root.directory
	port := &deliveryToolPort{owner: run}
	err = port.commitAdmissionCrossing(t.Context(), provider.SnapshotState{}, CrossingCut{
		Intent: CrossingIntent{ParticipantAddress: "participant.agent"}, Identity: admissionOperator{}, Record: record,
	})
	if !errors.Is(err, errAdmissionProbe) {
		t.Fatalf("the admission did not reach the claim: %v", err)
	}
	if len(rootStore.stopLocked) != 1 || !rootStore.stopLocked[0] {
		t.Errorf("the admission check saw the directory lock states %v", rootStore.stopLocked)
	}
	if len(runStore.runLocked) != 1 || !runStore.runLocked[0] {
		t.Errorf("the claim saw the directory lock states %v", runStore.runLocked)
	}
	if rootStore.locked() {
		t.Error("the refused admission kept the directory locked")
	}
	rootStore.directory, runStore.directory = nil, nil
}
