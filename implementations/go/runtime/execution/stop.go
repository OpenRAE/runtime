package execution

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/OpenRAE/rae/implementations/go/base/fault"
)

// StopCause identifies why the runtime stopped an execution.
type StopCause string

// EmergencyStop is the cause of a stop that ordinary cancellation cannot give.
const EmergencyStop StopCause = "emergency-stop"

var (
	// ErrEmergencyStop reports that a committed stop prevents the effect.
	ErrEmergencyStop = fault.New(fault.Conflict, "runtime-emergency-stop", nil)
	// ErrStopUnsupported reports that the installation cannot enforce a stop.
	ErrStopUnsupported = fault.New(fault.Conflict, "runtime-emergency-stop-unsupported", nil)
)

// IsEmergencyStop reports whether a committed stop caused the error.
func IsEmergencyStop(err error) bool { return errors.Is(err, ErrEmergencyStop) }

// Binding identifies one execution in the ledger of its root owner.
// Position is the ledger position that authorized the grant or the command.
type Binding struct {
	Target      string `json:"target"`
	Run         string `json:"run"`
	RootID      string `json:"root_id"`
	ParentID    string `json:"parent_id"`
	ExecutionID string `json:"execution_id"`
	JournalID   string `json:"journal_id"`
	Epoch       int64  `json:"epoch"`
	Position    int64  `json:"position"`
}

// EffectGrant permits one backend invocation until the deadline.
// Ancestors gives each execution ID from the root to the parent.
type EffectGrant struct {
	Binding       Binding
	Ancestors     []string
	GrantID       string
	Attempt       int64
	RequestDigest string
	Deadline      time.Time
}

// StopCommand identifies one stop at one backend boundary.
type StopCommand struct {
	Binding  Binding   `json:"binding"`
	StopID   string    `json:"stop_id"`
	Revision int64     `json:"revision"`
	Cause    StopCause `json:"cause"`
	Boundary string    `json:"boundary"`
}

// StopObservation is the backend evidence for one stop command.
type StopObservation struct {
	Command    StopCommand `json:"command"`
	Sequence   int64       `json:"sequence"`
	ObservedAt time.Time   `json:"observed_at"`
	ExpiresAt  time.Time   `json:"expires_at"`
	Stopped    bool        `json:"stopped"`
}

// Supervisor is the backend-owned enforcement boundary.
// The runtime calls each method with a time limit and can repeat a call.
type Supervisor interface {
	// VerifyJournal refuses a position below the highest position that the supervisor retained for the root.
	// The supervisor retains each position that it accepts. An owner calls it before and after the epoch advances.
	// An empty journal ID is valid only if the supervisor retained no journal for the root.
	VerifyJournal(ctx context.Context, root Binding) error
	// Boundaries gives each boundary that can hold work of the execution. An empty result is unsupported.
	Boundaries(ctx context.Context, execution Binding) ([]string, error)
	// AuthorizeEffect installs one single-use grant. The supervisor isolates the work at the deadline.
	// It always refuses a grant if it retained a stop for the execution or for one of its ancestors.
	AuthorizeEffect(ctx context.Context, grant EffectGrant) error
	// Contain retains the stop, isolates the work and refuses its outstanding grants.
	Contain(ctx context.Context, command StopCommand) error
	// Stop ends the work without the cooperation of the workload.
	Stop(ctx context.Context, command StopCommand) error
	// ObserveStop gives current authenticated evidence for the command.
	ObserveStop(ctx context.Context, command StopCommand) (StopObservation, error)
}

// StopWorker is the optional worker authority that reports a committed stop.
type StopWorker interface {
	Stopped(ctx context.Context, reference EngineReference) (bool, error)
}

type effectGrantKey struct{}

// WithEffectGrants attaches the installed grants to one backend invocation.
func WithEffectGrants(ctx context.Context, grants ...EffectGrant) context.Context {
	return context.WithValue(ctx, effectGrantKey{}, slices.Clone(grants))
}

// EffectGrants gives the grants of the current backend invocation.
// The result is empty if no supervisor is installed.
func EffectGrants(ctx context.Context) []EffectGrant {
	grants, _ := ctx.Value(effectGrantKey{}).([]EffectGrant)
	return slices.Clone(grants)
}
