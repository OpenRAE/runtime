package control

import (
	"slices"
	"testing"

	"github.com/OpenRAE/rae/implementations/go/contract/binding"
	runtimecontract "github.com/OpenRAE/rae/implementations/go/contract/runtime"
)

func TestTerminalStatusUnionsChangedAddresses(t *testing.T) {
	var status binding.OperationStatusV1
	result := settlement{state: stateSucceeded, changedAddresses: []string{"participant.a", "participant.a"}, applied: &runtimecontract.ApplyResult{ChangedAddresses: []string{"participant.a", "participant.b", "participant.b"}}}
	if err := setTerminalStatus(&status, result, "2026-01-02T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	changed, _ := status.ChangedAddresses.Value()
	if !slices.Equal(changed, []string{"participant.a", "participant.b"}) {
		t.Fatalf("changed addresses = %v", changed)
	}
}
