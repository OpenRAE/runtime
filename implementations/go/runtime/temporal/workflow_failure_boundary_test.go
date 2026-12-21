package temporal

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	sdkclient "go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

func TestWorkflowsRefuseMalformedReferencesBeforeActivities(t *testing.T) {
	for _, run := range []func(workflow.Context, json.RawMessage) (string, error){operationWorkflow, supervisionWorkflow, runWorkflow, experimentWorkflow} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.ExecuteWorkflow(run, json.RawMessage(`{}`))
		if err := env.GetWorkflowError(); err == nil {
			t.Fatal("malformed reference started a workflow")
		}
	}
}

func TestOperationWorkflowObservesPendingStateUntilTerminalEvidence(t *testing.T) {
	vector := readPythonVectors(t).Starts[0]
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetStartWorkflowOptions(sdkclient.StartWorkflowOptions{ID: vector.ID})
	env.RegisterActivityWithOptions(func(context.Context, operationReference) (string, error) { return "running", nil }, activity.RegisterOptions{Name: invokeName})
	observed := 0
	env.RegisterActivityWithOptions(func(context.Context, operationReference) (string, error) {
		observed++
		if observed == 1 {
			return "running", nil
		}
		return "succeeded", nil
	}, activity.RegisterOptions{Name: observeName})
	env.ExecuteWorkflow(operationWorkflow, vector.Payload)
	checkWorkflowState(t, env, "succeeded")
	if observed != 2 {
		t.Fatal("pending observation skipped the next readback")
	}
}

func TestRuntimeSequenceCancellationInterruptsPendingPolling(t *testing.T) {
	vector := readPythonVectors(t).Starts[2]
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetStartWorkflowOptions(sdkclient.StartWorkflowOptions{ID: vector.ID})
	env.RegisterActivityWithOptions(func(context.Context, json.RawMessage) (string, error) { return "pending", nil }, activity.RegisterOptions{Name: advanceName})
	env.RegisterDelayedCallback(env.CancelWorkflow, time.Millisecond)
	env.ExecuteWorkflow(runWorkflow, vector.Payload)
	if err := env.GetWorkflowError(); err == nil {
		t.Fatal("canceled pending sequence completed successfully")
	}
}
