# Runtime packages

These packages support execution, state, and results.
See the [HTTP control plane](http.md) for the transport boundary.

## Emergency stop

An emergency stop prevents more work in one execution and its descendants.
It tells the backend supervisor to contain and stop the active work.
Ordinary cancellation has a different meaning.
The [design](../../decisions/issue-6-emergency-stop.md) gives the full rules.

1. Install the backend supervisor with `control.NewWithSupervisor(target, options, supervisor)`.
2. Select the execution ID.
3. Call `control.EmergencyStop(ctx, plane, identity, request)`.
4. Keep the receipt.
5. Call `control.EmergencyStatus(ctx, plane, identity, request)` until the status is `stopped`.

Use a run scope, an experiment ID or an operation ID as the execution ID.
The run scope is known before the work starts, so use it for active work without a receipt.
A stop of the root run covers all its mounted runs.

Both calls need the operator scope.
The authority receives the action `emergency_stop` or `emergency_status`.
The `control.StopRequest` fields are `ExecutionID`, `StopID` and `Revision`.
Use a positive revision above the last revision for this execution.
Send the same request after a lost response.
The same actor gets the original receipt.
The stop ID of the current stop with a different revision gives a conflict.
An old revision also gives a conflict.
A new revision needs new evidence.

The `control.StopReceipt` identifies the request, target, run, root and cause.
The cause is `execution.EmergencyStop`.
The receipt confirms the ledger write only.

| Status | Meaning |
| --- | --- |
| `unsupported` | There is no supervisor, or the supervisor gave no boundary. |
| `missing` | A boundary has no evidence. |
| `stale` | The evidence expired or came from an old owner epoch. |
| `pending` | Current evidence shows that work continues. |
| `stopped` | Current evidence shows cessation at each boundary. |

Only `stopped` means success.
The call gives an error if the ledger cannot keep a new observation.
It also gives an error if a new observation of active work has a sequence that is not higher.
A stop stays in effect if the evidence expires.
The stop does not reverse completed effects.
It does not start compensation or cleanup.
A reset of an embedding control cannot start the execution again.
Use a new execution ID and new authorization for new work.

New work in a stopped execution gives `execution.ErrEmergencyStop`.
Use `execution.IsEmergencyStop` to identify this error.
A store that cannot record a stop gives `execution.ErrStopUnsupported` and no receipt.
An owner that is closed or has lost its lease gives an error and no receipt.
The supervisor then contains the work at the grant deadline.

### Supervisor

The backend implements `execution.Supervisor`.
The owner uses the same supervisor for its mounted runs.
The supervisor must obey these rules:

- `VerifyJournal` refuses a position below the highest position that the supervisor retained for the root.
  It also retains each position that it accepts. The owner calls it before and after each new epoch.
- `Boundaries` gives each boundary that can hold work of the execution.
- `AuthorizeEffect` installs one grant. One invocation can use it before its deadline.
  It always refuses a grant if the supervisor retained a stop for the execution or for one of its `Ancestors`.
- `Contain` retains the stop, isolates the work and refuses its outstanding grants.
- `Stop` ends the work without help from the workload.
- `ObserveStop` gives authenticated evidence with an increasing sequence and an expiry time.

The backend reads the current grants with `execution.EffectGrants(ctx)`.
A hosted tool action has no backend call, so only `AuthorizeEffect` receives its grant.
It must isolate the work at the deadline, also without a connection to the runtime.
Keep the evidence validity period at or below `Supervision.Observation`.

`control.New` installs no supervisor.
It can record a stop and prevent new work, but its status is `unsupported`.
It refuses all effects on a ledger that a supervised owner used.
A supervised owner refuses `AssignTrial`, because its journal cannot cover a remote host.

### Stores and workers

The supplied stores implement `provider.StopStore`.
`control.NewWithSupervisor` refuses a store without this interface.
The runtime worker authority implements `execution.StopWorker`.
A worker finds the installed grant in the `Effect` field of `execution.InvocationGrant`.
A reconciliation control has its grant in the `Effect` field of `execution.ControlDeliveryGrant`.
The HTTP grant documents do not contain these fields. The supervisor has the grant before the response.

The ledger of a mounted run stays with its root and its parent.
An owner refuses the ledger if it opens as an independent root, or under a different root or parent.
A Temporal workflow returns `emergency-stop` as its result after a stop.
