package control

import (
	"context"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	"github.com/OpenRAE/rae/implementations/go/contract/diagnostic"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
)

type backendPlan interface {
	binding.ProvisioningPlanV1 | binding.OrchestrationPlanV1 | binding.EvaluationPlanV1
}

// applyDetached gives the backend its own copy of the plan. The runtime keeps the
// original as the authority for the result, so a backend must not share its storage.
func applyDetached[T backendPlan](plan T, apply func(context.Context, T, binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error)) func(context.Context, binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
	return func(ctx context.Context, snapshot binding.RuntimeSnapshotV1) (runtimecontract.ApplyResult, error) {
		var detached T
		if err := encodeTo(plan, &detached); err != nil {
			return runtimecontract.ApplyResult{}, err
		}
		return apply(ctx, detached, snapshot)
	}
}

func validateDetached(ctx context.Context, plan binding.ProvisioningPlanV1,
	validate func(context.Context, binding.ProvisioningPlanV1) ([]diagnostic.Diagnostic, error)) ([]diagnostic.Diagnostic, error) {
	var detached binding.ProvisioningPlanV1
	if err := encodeTo(plan, &detached); err != nil {
		return nil, err
	}
	return validate(ctx, detached)
}
