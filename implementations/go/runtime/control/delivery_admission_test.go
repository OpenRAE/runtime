package control

import (
	"errors"
	"testing"

	"github.com/OpenRAE/runtime/implementations/go/runtime/provider"
)

func TestDeliveryToolAdmissionBlocksNewClaimsWhenTheRunCannotAdmit(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(*admissionProbe)
		blocked provider.NewClaimBlock
	}{
		{"available", func(*admissionProbe) {}, provider.ClaimAllowed},
		{"stopped", func(probe *admissionProbe) { probe.rootStore.stopped = true }, provider.BlockCurrentState},
		{"reserved by another run", func(probe *admissionProbe) { probe.root.directory.reserved = probe.root }, provider.BlockCurrentState},
	} {
		t.Run(row.name, func(t *testing.T) {
			probe := newAdmissionProbe(t)
			row.prepare(probe)
			if err := probe.admit(t.Context()); !errors.Is(err, errAdmissionProbe) {
				t.Fatalf("the admission did not reach the claim: %v", err)
			}
			if claims := probe.runStore.claims; len(claims) != 1 || claims[0].NewClaimBlocked != row.blocked {
				t.Fatalf("the admission claimed with %+v, want block %v", claims, row.blocked)
			}
		})
	}
}

func TestDeliveryToolAdmissionStopsWhenTheStopStateIsUnavailable(t *testing.T) {
	probe := newAdmissionProbe(t)
	unavailable := errors.New("fixture stop state unavailable")
	probe.rootStore.stopErr = unavailable
	if err := probe.admit(t.Context()); !errors.Is(err, unavailable) || len(probe.runStore.claims) != 0 {
		t.Fatalf("the admission made %d claims without the stop state: %v", len(probe.runStore.claims), err)
	}
	if probe.rootStore.locked() {
		t.Error("the failed admission kept the directory locked")
	}
}
