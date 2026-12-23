package control_test

import (
	"context"
	"errors"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/backend/stub"
	"github.com/OpenRAE/runtime/implementations/go/runtime/control"
	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

// consumerSupervisor needs only the public packages.
type consumerSupervisor struct{ commands int }

var _ execution.Supervisor = (*consumerSupervisor)(nil)

func (*consumerSupervisor) VerifyJournal(context.Context, execution.Binding) error { return nil }

func (*consumerSupervisor) Boundaries(context.Context, execution.Binding) ([]string, error) {
	return []string{"native"}, nil
}
func (*consumerSupervisor) AuthorizeEffect(context.Context, execution.EffectGrant) error { return nil }
func (s *consumerSupervisor) Contain(context.Context, execution.StopCommand) error {
	s.commands++
	return nil
}
func (*consumerSupervisor) Stop(context.Context, execution.StopCommand) error { return nil }
func (*consumerSupervisor) ObserveStop(_ context.Context, command execution.StopCommand) (execution.StopObservation, error) {
	return execution.StopObservation{Command: command, Sequence: 1}, nil
}

type consumerAuthority struct{}

func (consumerAuthority) Authorize(context.Context, control.Identity, string, string) error {
	return nil
}

type consumerIdentity struct{ target string }

func (consumerIdentity) ActorRef() string    { return "operator" }
func (consumerIdentity) ScopeRef() string    { return "role:operator" }
func (i consumerIdentity) TargetRef() string { return i.target }

//nolint:ireturn // The consumer uses the sealed public target.
func consumerTarget(t *testing.T) (control.Target, string) {
	t.Helper()
	manifest, err := stub.Manifest(stub.Options{WithOrchestrator: true, WithEvaluator: true, WithRealizationEnvelope: true})
	if err != nil {
		t.Fatal(err)
	}
	provisioner, provisionErr := stub.NewProvisioner()
	orchestrator, orchestrateErr := stub.NewOrchestrator()
	evaluator, evaluateErr := stub.NewEvaluator()
	if err = errors.Join(provisionErr, orchestrateErr, evaluateErr); err != nil {
		t.Fatal(err)
	}
	target, err := control.NewTargetWithOptions(manifest, control.Components{Provisioner: provisioner, Orchestrator: orchestrator, Evaluator: evaluator},
		control.TargetOptions{Name: "consumer"})
	if err != nil {
		t.Fatal(err)
	}
	return target, "target:consumer"
}

func TestStopConsumer(t *testing.T) {
	supervisor := new(consumerSupervisor)
	target, name := consumerTarget(t)
	plane, err := control.NewWithSupervisor(target, control.Options{Store: store.NewMemory(), Authority: consumerAuthority{}}, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := plane.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	request := control.StopRequest{ExecutionID: "run:default", StopID: "stop-1", Revision: 1}
	receipt, err := control.EmergencyStop(t.Context(), plane, consumerIdentity{name}, request)
	if err != nil || receipt.Request != request || receipt.Cause != execution.EmergencyStop || supervisor.commands != 1 {
		t.Fatalf("receipt = %+v, %v", receipt, err)
	}
	if status, statusErr := control.EmergencyStatus(t.Context(), plane, consumerIdentity{name}, request); statusErr != nil || status != control.StopMissing {
		t.Fatalf("status = %q, %v", status, statusErr)
	}
}
