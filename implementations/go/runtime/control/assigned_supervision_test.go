package control

import (
	"testing"
	"time"

	"github.com/OpenRAE/runtime/implementations/go/runtime/profile"
	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
)

func TestAssignedPublicOwnersKeepTheirProfilesAndCapacities(t *testing.T) {
	inputs := experimentRealizationFixture(t)
	fixture, _ := experimentRuntimeOwner(t, inputs)
	for _, durable := range []bool{false, true} {
		name := "memory"
		if durable {
			name = "sqlite"
		}
		t.Run(name, func(t *testing.T) {
			ledger := store.NewMemory()
			expected := DefaultSupervision()
			expectedProfile := profile.P0
			if durable {
				ledger = assignedSQLiteStore(t, t.TempDir())
				expectedProfile = profile.P1
			}
			expected.Admission, expected.Observation = 15*time.Second, 15*time.Second
			expected.Commit, expected.Drain = 15*time.Second, 15*time.Second
			owner := assignedPublicOwnerWithStore(t, fixture.target, inputs, ledger)
			if owner.supervision != expected {
				t.Fatalf("assigned %s supervision = %+v, want %+v", name, owner.supervision, expected)
			}
			if owner.operatingProfile != expectedProfile {
				t.Fatalf("assigned %s profile = %s, want %s", name, owner.operatingProfile, expectedProfile)
			}
		})
	}
}
