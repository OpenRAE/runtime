package provider

import (
	"context"
	"time"

	"github.com/OpenRAE/runtime/implementations/go/runtime/execution"
)

// EffectAdmission proposes one grant under the retained ancestry of its execution.
type EffectAdmission struct {
	Grant      execution.EffectGrant
	Boundaries []string
}

// StopRecord is the durable stop of one execution. Its command has no boundary.
type StopRecord struct {
	Command    execution.StopCommand `json:"command"`
	ActorID    string                `json:"actor_id"`
	Scopes     []string              `json:"scopes"`
	RecordedAt time.Time             `json:"recorded_at"`
}

// StopAdmission proposes one stop and its audit event.
// Ancestors starts at the root and ends at the parent.
type StopAdmission struct {
	Record     StopRecord
	Ancestors  []string
	Boundaries []string
	Audit      AuditEvent
}

// StopView is one consistent read of the stop journal.
// A zero Execution shows that the journal has no entry for the requested ID.
type StopView struct {
	JournalID       string
	Position, Epoch int64
	Protected       bool
	Execution       execution.Binding
	Ancestors       []string
	Boundaries      []string
	Stop            *StopRecord
	Evidence        []execution.StopObservation
}

// StopStore gives one order to effect grants, stops and evidence in the root ledger.
type StopStore interface {
	// GrantEffect records one grant. A stop of the execution or an ancestor gives execution.ErrEmergencyStop.
	GrantEffect(ctx context.Context, admission EffectAdmission) (execution.EffectGrant, error)
	// CommitStop records the stop and its audit event. An identical stop gives the original record and can add boundaries.
	CommitStop(ctx context.Context, admission StopAdmission) (StopRecord, error)
	// CommitStopEvidence replaces the evidence of one boundary with a higher sequence of the current epoch.
	CommitStopEvidence(ctx context.Context, observation execution.StopObservation) error
	// LoadStop reads the entry of one execution.
	LoadStop(ctx context.Context, executionID string) (StopView, error)
	// ExecutionStopped reports whether the journal has a stop for one of the execution IDs.
	ExecutionStopped(ctx context.Context, executionIDs []string) (bool, error)
	// LoadStopRecords gives each retained stop in execution order.
	LoadStopRecords(ctx context.Context) ([]StopRecord, error)
}
