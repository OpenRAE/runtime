# Emergency stop for an execution

This design applies to the [public Go interface](../public/api/runtime.md).
It specifies the behavior for issue 6.
The [repository boundary](issue-1891-runtime-repository-boundary.md) puts live execution in the runtime.
The runtime owns the stop cause, receipt, observations and ledger records.
The backend owns credentials, incident controls, isolation and device safety.
The backend manifest and planner stay in SDL.
A manifest alone cannot give execution authority.

## Data flow

```mermaid
flowchart LR
    subgraph Embedding application
        A[Authenticated caller]
        P[Authority]
    end
    subgraph Runtime owner
        C[Control and admission]
        G[Grants]
        V[Observation checks]
    end
    subgraph Store boundary
        L[(Root ledger)]
        D[(Run ledger)]
    end
    subgraph Temporal boundary
        W[Workflow and activity worker]
    end
    subgraph Backend boundary
        B[Supervisor]
        E[Work and descendants]
    end
    A -->|identity and stop request| C
    C -->|action and target| P
    P -->|decision| C
    C -->|stop and audit| L
    L -->|receipt and membership| C
    C -->|receipt and current result| A
    G -->|ancestry and grant claim| L
    L -->|epoch and stop state| G
    G -->|operation claim| D
    G -->|execution reference| W
    W -->|grant request| G
    G -->|grant or cause| W
    G -->|grant| B
    W -->|activity call with grant| B
    C -->|containment and stop commands| B
    B -->|bounded authority or isolation| E
    B -->|authenticated observation| V
    V -->|sequence and evidence| L
    V -->|coverage and freshness| C
```

## Execution tree

The root owner keeps one stop journal in its ledger.
The journal covers the root run and all the runs that the root mounts.

| Execution | ID | Parent |
| --- | --- | --- |
| Root run | Root run scope | None |
| Mounted run | Run scope | Root run |
| Experiment | Experiment ID | Root run |
| Trial run | Run scope | Experiment |
| Operation | Operation ID | Parent operation or run |

The caller knows each run scope before the work starts.
Thus the caller can stop active work without an operation receipt.
The first journal entry for an ID binds its root, parent and ancestors.
A different parent for the same ID gives a conflict.
A retry with the same idempotency key keeps the operation ID.
A new attempt gets a new grant.
Worker replacement and store transfer keep the ID and the journal.

The ledger of a mounted run retains its root identity and its parent.
A root ledger gets a random identity at its first mount.
The owner refuses each of these ledgers before recovery:

- A mounted run that opens as an independent root.
- A mounted run under a different root or a different parent.
- A ledger with its own stop journal that opens as a mounted run.

Thus a run cannot lose a stop when its ledger opens under a different owner.
The root checks the ledger before it records the mount, so a refused ledger does not reserve the run scope.
The check of the stop journal also applies if the new root has no stop store.
A mounted run from an earlier version gets this record at its next mount.

An assigned trial host has its own root and its own journal.
Its owner must stop that root separately.
A supervised owner refuses a remote assignment, because its journal cannot cover the other host.

## Order of grants and stops

A root ledger transaction gives the order for each grant and each stop.
The grant transaction checks the owner epoch, the ancestry and each ancestor stop.
A stop before the grant prevents the effect.
A grant before the stop puts the work inside the containment boundary.
Each grant adds its boundaries to the execution and to all its ancestors.
Thus one entry shows the full coverage of a stop.
An unknown transaction result gives no permission to start.
The owner cancels an operation that did not get a grant.
The operation status gives the stop or the missing authority as the cause.

A grant identifies the execution, ancestors, attempt, request digest, journal, epoch and deadline.
The owner installs the grant with `AuthorizeEffect` before it calls the backend.
The call context also carries the grant.
A native callback, an operation provider and a worker use the same rule.
A worker gets the grant in the `Effect` field of `execution.InvocationGrant`.
The harness starts a hosted tool action, so the supervisor alone holds that grant.
The backend reads the grant with `execution.EffectGrants`.

The supervisor can receive a grant after a later stop.
Two rules prevent work in this case:

- The supervisor refuses a grant if it retained a stop for the execution or for an ancestor.
- The owner checks for a stop again after the installation and before the start.

A stop after the second check finds an installed grant, so `Contain` includes it.
The first rule also applies to a grant from a replaced owner.
If the supervisor refuses the grant, the owner reads the ledger and keeps the emergency cause.
The supervisor lets one invocation use the grant.
It isolates the work at the deadline without a runtime call.

These calls start an effect and need a grant:

- A native plan, participant, time or trial callback.
- An operation provider start, in the owner or in a worker.
- A workflow step.
- A scheduled action, or each action of a concurrent batch.
- A delivery invocation or a hosted tool action.
- A mixed time grant or a mixed bridge start.
- A reconciliation delivery, in the owner or to a worker.

Validation, observation and evidence calls do not start an effect.
They continue after a stop, so the ledger keeps completed effects.
The owner also checks for a stop before a claim, a sequence step, an assignment and a reconciliation command.
Two workers can claim the same invocation while a stop commits.
The owner cancels the invocation only if no worker consumed it.

The stop path has no rollback, compensation or cleanup step.
A stopped workflow does not start automatic compensation.
A stopped trial cannot start its capture or cleanup phase.
Ordinary cancellation keeps its own rules.

## Containment

The owner commits the stop before it calls the backend.
It then asks the supervisor for more boundaries and adds them to the entry.
It sends `Contain` and `Stop` to each boundary.
Each method has its own call capacity and time limit.
Thus a blocked method cannot prevent the other method.
These calls do not use the capacity of ordinary effects and controls.
A new owner sends the commands again after a restart.
At the same time it asks the supervisor for more boundaries, because the restart can interrupt the first request.
A blocked command does not use the time limit of this request.
If the request fails, each status call does it again before it gives a result.
A status check sends them again while the evidence is incomplete.
The stop ID and revision stay the same for each delivery.

## Evidence

The ledger keeps the last observation for each boundary.
The transaction refuses an observation if one of these conditions is true:

- The command is not the current stop.
- The boundary is not in the entry.
- The epoch is not the current owner epoch.
- The sequence is not higher than the last sequence for that boundary and epoch.

The owner refuses an observation from before the stop or from the future.
It also refuses expired evidence and a validity period above the observation budget.
The status call gives an error if the ledger cannot keep a new observation.
Older evidence is then not a result.
The owner keeps the observation until the ledger retains it or newer evidence.
A boundary that restarts its sequence can report active work with a sequence that is not higher.
Retained cessation does not replace this observation, so the status call gives an error until a higher sequence arrives.
The status uses the first applicable row.

| Status | Condition |
| --- | --- |
| `unsupported` | There is no supervisor, or the supervisor reports no boundary. |
| `missing` | A boundary has no evidence. |
| `stale` | A boundary has expired evidence or evidence from an old epoch. |
| `pending` | A boundary has current evidence that work continues. |
| `stopped` | Each boundary has current evidence of cessation. |

A receipt, a workflow result and a backend acknowledgement are not evidence.
A stop stays in effect for each status.

## Storage

The store keeps one cell for each execution in a new cell family.
The catalog has an optional stop index.
The index has the format, journal ID, position, entry count and protection flag.
Each write increases the position.
A new owner epoch also increases it.
The first grant sets the protection flag.
The stop, its audit event and the index change in one transaction.
An unchanged catalog keeps its original bytes.
A reader without this feature refuses the new index.
The SQLite user version and the table definition do not change.

Admission checks the key, digest, scope, ancestry, limits and count of each entry.
An entry has a maximum of 64 boundaries and 64 ancestors.
A missing index with stop entries is an error.

`control.New` gives no supervisor.
It keeps its original behavior for a store without a stop journal.
It checks for a stop before each effect.
It refuses all effects if the protection flag is set.
A store without `provider.StopStore` cannot record a stop.

## Recovery

A supervised root owner uses this order:

1. Bind the target and run.
2. Read the stop journal and call `VerifyJournal`.
3. Advance the owner epoch and the journal position.
4. Call `VerifyJournal` again with the new position.
5. Recover the retained operations.
6. Send the retained stop commands again.

A mounted run opens after its root, so it uses the verified journal and the new epoch.
Recovery observes interrupted effects and does not start them again.

The supervisor must retain the highest position from each grant, command and accepted verification before it acts.
`VerifyJournal` compares the ledger position with this retained position.
A lower position shows an old copy, and the owner does not open.
The second call prevents the reuse of an epoch.
A copy from before an owner has a lower position than that owner.
The owner starts no work in the new epoch before the second call succeeds.
An old copy without a stop index has no journal ID.
The supervisor refuses it if it retained a journal for the same root.
A stop that did not reach the supervisor before the loss of the ledger cannot be found.

SQLite restore also compares the replaced database with the backup.
It refuses a different journal and a lower position.

## Temporal execution

The owner sends the stop commands independently of the workflow.
A worker claim gets the grant before the ledger consumes the invocation.
A stop before the claim cancels the operation with the emergency cause.
The activity then returns `emergency-stop`, and the workflow ends.
An operation that started keeps its observations.
Its workflow returns `emergency-stop` if the operation does not succeed.
A failed lookup of the stop is not a result.
The workflow then uses its indeterminate activity, which does the lookup again and does not start an effect.
The workflow fails if this lookup also fails.
Run and experiment workflows end when a sequence step finds the stop.

Existing results keep their command order.
Only the new result selects the new terminal branch.
Existing histories cannot contain this result, so replay needs no version marker.
An old workflow worker refuses the new result and fails the workflow.
It does not start more work.

## Security checks

| Asset and boundary | Threat | Control | Verification |
| --- | --- | --- | --- |
| Execution at the API | False identity or foreign target | Authority, operator scope and retained scope | TestStopScope |
| Ancestry at the store | Concurrent child or replay | Root transaction, immutable parent and retained root identity | TestStopRace, TestStopOperation, TestStopRunAncestry, TestStopFormerRoot, TestStopRunParent, TestMemoryContract |
| Effects at the backend | Delayed grant or lost connection | Epoch and supervisor deadline | TestStopEffectStarts, TestStopActiveTrial, TestStopTools, TestStopExpiry, TestStopExpiryProcess, TestStopProcess, TestStopDelayedGrant, TestStopDuringInstallation |
| Evidence at the backend | False cessation | Command identity, sequence and time checks | TestStopEvidence, TestStopEvidenceWrite, TestStopSequenceRestart, TestStopCoverage, TestStopLostBoundaries |
| Recovery at the store | Old copy or incomplete write | Catalog checks and retained position | TestStopRestore, TestStopReplacedLedger, TestStopRecovery, TestStopInterrupted, TestStopBlockedRecovery |
| History at Temporal | Restart after replay | Owner check and terminal cause | TestStopReplay, TestStopActivity, TestStopLookupRecovery, TestTemporalStopRecovery |
| Controls at the worker | Reconciliation or duplicate claim after a stop | Grant for each reconciliation and a check of the consumed state | TestStopReconcile, TestStopSuppliedControl, TestStopPendingControl, TestStopDuplicateClaim |
| Secrets at diagnostic outputs | Disclosure through errors | Fixed codes and audit fields | TestStopRedaction |

The runtime uses the actions `emergency_stop` and `emergency_status` for the two calls.
The authority can thus permit evidence retrieval without permission to stop.
A dishonest supervisor can give false evidence.
The runtime cannot independently prove physical isolation.
A network failure can delay containment until the grant expires.
