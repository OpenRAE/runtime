# Coordinated runtime profile for Coldlight

[ADR-125](adrs/adr-125-coordinated-runtime-profile.md) proposes this contract for OpenRAE/runtime.
The [public API map](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/issue-1825-public-go-api.md) defines the repository boundary.
The split and the Go port make no P3 claim.

## Current behavior

Paths start at `implementations/go/runtime` in module `github.com/OpenRAE/runtime/implementations/go`.
In `profile/profile.go`, `DeclarationFor(P3)` returns `coordinatedDeclaration()`.
It has `Available=false`, no guarantees or required capabilities, and the nonclaim `future-coordination`.
Its actor boundary is `unavailable` and its recovery observation is `future-unspecified`.
`Select(P3)` returns `ErrProfileUnavailable`.
`control/owner.go` applies this check in `checkProfile` before `start` admits the run.

Keep `ephemeralDeclaration`, `durableDeclaration` and `servedDeclaration` in `profile/profile.go` unchanged.
P0 uses process memory. P1 requires a matching local owner lease.
Both trust the embedder. P2 uses authenticated HTTP with one worker over P1.
See `control/owner.go` (`checkProfile`) and `httpapi/handler.go` (`New`).
Each store has one target and one run.

## Proposed declaration

`runtime/profile` owns the declaration. Only the last delivery slice changes selection.

- `Profile=P3`, `Label=coordinated`, `OneTargetPerStore=true`, `OneRunPerStore=true`.
  `Available` stays `false` until the last slice passes. It then becomes `true`.
  Each store also has one service tenant.
- `ActorBoundary=embedder`. Coldlight supplies the authenticated tenant and actor.
- `RecoveryObservation=optional-indeterminate`. An authored operation can require stronger evidence.
- `Guarantees` contains exactly the identifiers in the table below.
- `Nonclaims` contains `multi-owner` (simultaneous writers on one ledger), `high-availability`, `exactly-once-effects`, `global-ordering`, `restore-continuity`, `scheduling-continuity` and `authenticated-transport`.
  P3 gives no fairness, latency, failover time or resource quota guarantee.
- `RequiredCapabilities` includes all P1 facts from `baseDeclaration` and `durableDeclaration` in `profile/profile.go`.
  These are `store.atomic-claims`, `store.atomic-terminal`, `store.audit`, `store.durable`, `store.owner-lease`, `store.revision-cas`, `store.scope-bound`,
  `core.actor-context`, `core.mutation-authority` and `core.startup-reconciliation`.
  Add only `store.tenant-scope`, `store.fenced-session`, `store.consistent-reads`, `core.tenant-authorization` and `execution.scoped-dispatch` (all planned).

Each component supplies only its own facts. The canonical declaration decides which facts are necessary.

- The planned `AcquireFenced` checks the store facts, then takes only the exclusive lease. It changes no durable state.
- `control.New` checks the store, core and dispatcher facts. On refusal, the host closes the lease.
- Only after all checks pass does `control.New` call the planned `AdvanceEpoch`. Ledger access and dispatch follow.
- `control` supplies `core.tenant-authorization`. The installed dispatcher supplies `execution.scoped-dispatch`.

Use `profile/profile.go` (`NewStoreCapabilities`, `RequireCapabilities`) with the planned store facts in the closed list.
Reject missing facts by identifier. Never select a weaker profile.
A provider declaration alone gives no evidence of conformance.

## Authority and data flow

Each group shows a trust boundary. Repeat the ledger and execution scope for each tenant, target and run.

```mermaid
flowchart LR
    U[Caller] -->|credentials and request| H
    subgraph Host[Trusted embedder]
        H[Authenticate and authorize] -->|actor and permitted scope| R[Select owner]
    end
    subgraph Process[Runtime owner process]
        R -->|scoped command or query| C[Control plane]
        C -->|authorized receipt, view or audit| H
    end
    H -->|permitted output| U
    subgraph Storage[Durable provider]
        C -->|scope, epoch and transaction| L[(Ledger)]
        L -->|records, audit and snapshot revision| C
    end
    subgraph Delivery[Temporal namespace]
        C -->|dispatch reference| Q[(Task queues and history)]
    end
    subgraph Execution[Worker process]
        Q -->|task reference| W[Worker]
        W -->|authenticated claim and result| C
        C -->|single use grant| W
    end
    W -->|scoped request| B[External backend]
    B -->|effect evidence| W
```

`runtime/control` owns authorization, scheduling, publication and recovery.
Use `control/protocol.go` (`ControlPlane.Submit`, `Snapshot`, `TransitionParticipant`, `Audit`).
The host can supply the store, lease and clock through `Options`.
Use the clock for runtime timestamps. Never infer lease loss from wall time.

The planned `BindTenant` binds one ledger to an immutable tuple of service tenant, target and run.
Check the tuple each time the store opens.
The provider derives the ledger location from the tuple in one configured database.
Thus all contenders for a tuple use the same ledger and the same lease.
The host must give all contenders the same database. The runtime cannot detect a different one.
Route each request to its owner. Refuse the request if the host cannot identify the owner.
Use a distinct target instance for each tenant and root run.
A mounted run or a trial run has its own tuple, ledger, lease and epoch.
It must use P3, the tenant and target of its root run, and the same owner process.
Losing the root lease also stops its mounted runs, as `control/owner.go` (`assertRuntimeLease`) does now.
Remote mixed execution stays refused. See `control/owner.go` (`admitRuntimeOptions`).
The host maps authenticated scope to fixed resources.
Never derive authority from authored deployment tenants, request fields, paths, queue names or receipt IDs.
Check current permissions before each read, retry, mutation and resolution.
Check participant, episode and audience for participant views.
Keep the original actor and scope on the operation. Record a supervisor's own authority separately.
Keep raw snapshots, histories, evidence and audit inside the permitted scope.
Return value-free errors. Exclude credentials, payloads and foreign identifiers from diagnostics and rejection logs.

`runtime/provider` owns the protocol. `runtime/store` supplies the reference implementation.
Use separate PostgreSQL ledger schemas with restricted credentials and qualified names.
Deny access to foreign schemas and deny schema creation to runtime credentials.
Do not depend on row filters alone. Privileged users can bypass [row security](https://www.postgresql.org/docs/17/ddl-rowsecurity.html).
A compromised host or database administrator can defeat this isolation.

## Ownership and consistency

Each provider must give exclusive ownership, a durable epoch, atomic checks and one current view for each read.
The PostgreSQL text in this section describes the reference provider. Another provider can use different mechanisms.

`store/postgresql.go` (`postgresql.acquire`, `checkLock`) uses a session advisory lock.
Reuse that lock on a dedicated connection.
The planned `AcquireFenced` returns a lease and a store handle for that session and tuple.
After the complete composition check, `AdvanceEpoch` commits the next durable epoch. Recovery follows.
Never reuse an epoch within one ledger history. Refuse exhaustion or an ambiguous ledger binding.
Keep this epoch separate from `AdmitExecutionGeneration` in `store/operations.go`.

```mermaid
stateDiagram-v2
    [*] --> Waiting
    Waiting --> Admitting: Acquire exclusive lease
    Admitting --> Waiting: Refuse composition and close lease
    Admitting --> Recovering: Check composition and commit next epoch
    Admitting --> Lost: Lose lease
    Recovering --> Active: Validate state and classify pending work
    Recovering --> Blocked: Uncertain effect
    Blocked --> Active: Check resolution and release reservation
    Active --> Lost: Lose lease or fail ownership check
    Recovering --> Lost: Lose lease
    Blocked --> Lost: Lose lease
    Lost --> Waiting: Discard handle and cache, wait for provider release
```

Serialize transactions on that connection.
At Read Committed, lock the ledger metadata row with `SELECT FOR UPDATE` before reading state.
Check session ownership, tuple and epoch under that lock.
Hold the lock through commit. Apply this rule to every read, claim, decision, grant, stop, audit and publication.
A transaction on a mounted ledger must also prove current root ownership in the same atomic step.
A separate root check leaves time for a new root owner before the commit.
The reference provider holds the root lock and all mounted locks on one owner session.
It also checks the root identity and epoch in each mounted transaction.
Loss of that session aborts the open transaction and releases all of its locks.
A new owner must take the root before a mounted ledger.
Reject unbound access, including legacy writes. Never reconnect an old handle.
All writers must use this lock because successive statements can see different commits.
See PostgreSQL 17 [locking](https://www.postgresql.org/docs/17/explicit-locking.html) and [isolation](https://www.postgresql.org/docs/17/transaction-iso.html).
Keep external calls outside transactions.

On uncertainty, stop serving reads, scheduling, granting work and writing.
A contender waits for actual lease release. A process timeout gives no authority.
The next owner reloads durable state before admission.
A network partition can prevent progress.

A restored or promoted database can lack recent epochs and effects. The runtime cannot detect this from the ledger alone.
P3 makes no claim across such a change (`restore-continuity`).
The operator must fence the previous primary and start the restored ledger with effect admission closed.
Use `AtomicStore.StopEffectAdmission` before any other work. The stop is durable.
Use the restored ledger only to inspect and settle work. Start new work in a new run.
The [operating guide](../public/guides/supervised-execution.md) already requires this closed start.

The planned `ReadView` reads all data for one response in one current transaction on the primary.
One response is one view. This rule covers snapshots, operation status, receipts, participant views and audit.
Check ownership again before the response leaves the control plane. Discard the response if the check fails.
A response already sent can become old. It carries its revision.
Include the snapshot revision with snapshot data.
Never use a cache to authorize, schedule or answer a request.
If the owner retains operation records, refresh them inside that transaction.
Use `OperationChangeReader.LoadOperationChanges` for deltas or `Store.LoadRecords` for a full read.
Discard records on a scope or epoch change. Reload when the provider returns a reset.
Refuse a missing or corrupt retained change. Do not treat it as a reset.
An operation can change without a snapshot revision change.
See `store/operation_changes.go` (`LoadOperationChanges`) and `control/control_operation_changes.go` (`loadControlOperationCut`).

## Scheduling and recovery

Serialize conflicting work per ledger. Independent owners can run different ledgers concurrently.
The durable scheduling decision is the claim of the child operation. It contains the immutable scheduling link.
The scheduling pass commits its own running record before it claims a child.
The child claim and the reservation are two more commits. A stop can occur between any of them.
Only the commit of the running record, reservation, history heads and audit permits dispatch.
A concurrent batch dispatches only after all of its claims commit.
See `control/scheduling_dispatch.go` (`submitSchedulingDue`, `claimScheduledAction`, `claimBatch`).

P3 keeps the current recovery rule for an interrupted pass. It promises safety and no automatic continuation (`scheduling-continuity`).

- The pass becomes `INDETERMINATE`, also when it has no child. New work stays blocked until authorized resolution.
- A child claim without a reservation becomes cancelled. It never started an effect.
- The claim key comes from the request commitment. The same action thus cannot run again under a new claim.
- The first transition of a batch can persist reservations of peers without a claim. Recovery keeps these reservations.
- If blocked work or a kept reservation prevents progress, the host must start a new run.

See `control/recovery.go` (`classifyRecovery`) and `provider/claims.go` (`checkRetainedClaim`).
Never issue a second grant for a consumed claim.
Bind each action to its parent, participant, episode, instance and execution generation.
Use the same claim on retry.
Keep unique claims by actor, operation kind and key for the ledger lifetime.
Compare authority, request commitment and history on replay.
Commit the running record and reservation before the effect.
Commit terminal state, audit and any snapshot change together.
After an unknown commit result, read the durable claim before any retry.

Reuse these checks in the fenced transaction.

- `provider/claims.go` checks retries and new claims in `ValidateIdempotencyReplay` and `ValidateNewClaim`.
- `provider/scheduling.go` and `provider/delivery_claims.go` check links in `validSchedulingLink` and `validDeliveryInvocationRecord`.
- `provider/invocation.go` checks changes in `ValidateInvocationTransition`.
- `store/operations.go` checks claims in `claimRecord`. `store/commit.go` compares predecessors in `commitCut` and `commitInvocation`.
- `store/snapshot.go` checks history in `writeSnapshotChange`.

`runtime/execution` owns dispatch and worker grants. `runtime/temporal` supplies delivery.
Use a tenant [namespace](https://docs.temporal.io/namespaces) with restricted access and separate workflow, effect and control [task queues](https://docs.temporal.io/task-queue).
Use distinct routing per ledger within that namespace.
See `temporal/configuration.go` (`Configuration.Validate`) and `temporal/worker.go` (`NewWorker`).
[Worker identity](https://docs.temporal.io/workers#what-is-a-worker-identity) helps trace delivery. It gives no permission.
The host authenticates each worker connection and supplies the resulting `Identity`.
P3 has no worker transport of its own. The host must protect that transport and its credentials.
Then `control/worker_authority.go` (`authorizeWorker`) checks the backend scope and the configured worker.
It does not check a credential. Temporal access and queue names give no runtime authority.
Bind each grant to the tuple, epoch, generation, worker, request and remaining budget.
Consume it once by atomic comparison before invocation. Give workers no ledger credentials.
Reject stale publications and duplicate grants, including after redelivery.

A lease, grant check or revision comparison cannot stop a delayed backend call.
Only the resource can enforce a [fencing token](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html).
For a fenced resource, install the higher epoch before replacement work.
Use an injected backend with this capability. Keep the epoch outside published SDL records.
The resource must atomically reject older epochs at the point of change.
The host assigns each protected resource to one root ledger. Mounted runs use the epoch of that root.
Epochs of different ledgers have no order. A fence token thus contains the root ledger identity and its epoch.
The resource rejects a token from another ledger. The host changes the assignment only after evidence settles old effects.
Without resource enforcement, the runtime cannot detect that two ledgers use the same resource.
In-process component claims do not cover other processes.
A previous effect can still precede the new fence.
Without resource enforcement, keep conflicting work blocked until evidence proves cessation and outcome.
Refuse operations that require unavailable fencing or recovery support.

On startup or takeover, restore decisions, reservations, admission stops and pending operations.
Validate scoped observations against the original request and history.
Publish a proven effect with validated state. Require valid residual state for partial effects.
Accept absence only if no late effect can occur.
Otherwise record `INDETERMINATE` and retain the reservation.
Operator authority alone never releases a reservation.
`ResolveIndeterminateOperation` refuses a reserved invocation. See `control/resolution.go` (`resolutionParentBlocked`).
`ResolveBackendAbsence` needs a scoped supervisor, matching reconciliation evidence and a new resolution key.
The installed evidence owner must also verify that evidence. See `control/backend_absence.go`.
Never replay interrupted effects automatically. Cancellation and timeout prove no absence.

## Verification contract

Each test below is planned. Use real provider state and independent processes.
Method names refer to `provider/protocol.go` unless the table marks them as planned.
All methods use the planned fenced handle. A provider can implement the same semantics without PostgreSQL.

| Guarantee | Required provider operation | Observable test and success | Intended refusal |
| --- | --- | --- | --- |
| `tenant-isolation` | `BindTenant` (planned), `Store.AdmitRuntime`, `ReadView` (planned) | `TestP3TenantScope` uses equal IDs in two tenants. Each sees only its data. | Deny foreign handles, credentials, reads and mutations without disclosure. |
| `actor-scoped-idempotency` | `AtomicStore.ClaimRecord`, `Store.FindByIdempotency` | `TestP3Receipt` races identical requests and recovers one receipt after restart. | Reject a changed request or scope. Deny foreign receipt access. |
| `fenced-ownership` | `AcquireFenced` (planned), `AdvanceEpoch` (planned), `OwnerBinding.MatchesOwner` | `TestP3Takeover` starts contenders with the same tuple. One owns the ledger. After disconnect, one successor gets a higher epoch. | Reject the stale session even at the same revision. |
| `revision-cas` | `Store.CommitParticipantTransition`, `Store.CommitControlTransition`, `Store.SaveSnapshot` | `TestP3Revision` advances one revision for competing changes. | Reject stale revisions and history heads without writes. |
| `atomic-audit` | `AtomicStore.CommitTerminalOperation`, `Store.ReadAudit` | `TestP3AtomicCommit` interrupts publication. Reopen shows all changes or none. Exact retry leaves one event. | Reject conflicting retries and partial publication. |
| `consistent-reads` | `ReadView` (planned), `OperationChangeReader.LoadOperationChanges` | `TestP3ReadView` changes operations, snapshot and audit during reads. Each response shows one cut. A reset causes a reload. | Refuse stale output on disconnect or takeover. Refuse a corrupt change. |
| `scoped-scheduling` | `AtomicStore.ClaimRecord`, `Store.CommitParticipantTransition` | `TestP3Schedule` stops the owner after the pass record, after a child claim, between batch claims and after the reservation. No action runs two times and every persisted reservation remains. Another ledger progresses. | Reject new work until resolution. Reject a changed claim and foreign dispatch. |
| `single-use-grants` | `AtomicStore.AdmitExecutionGeneration`, `AtomicStore.CommitInvocationTransition` | `TestP3Redelivery` delivers twice through Temporal. Only one grant permits invocation. | Deny wrong workers, expired grants and late results. |
| `startup-reconciliation` | `AtomicStore.LoadRuntimeDecisions`, `Store.LoadRecords`, `AtomicStore.ClaimRecord`, `AtomicStore.CommitTerminalOperation` | `TestP3Recovery` kills the owner during an effect. Proven outcomes settle. Unknown effects remain indeterminate across restart. | Deny replay and conflicting effects. Deny release without verified evidence. |

For `TestP3TenantScope`, try forged tenant fields, revoked access and foreign schema credentials.
Check logs and responses for a unique secret from the other tenant.
For `TestP3Takeover`, try every write path with the old handle. Make sure that state and audit do not change.
Also end root ownership while a mounted transaction is open. Let another process take the root.
The former owner must not commit the mounted change, grant work or publish a result.
For `TestP3Receipt`, change the actor, scope, commitment and history in turn, also after restart.
For `TestP3AtomicCommit`, lose the commit reply, then send an exact retry and a conflicting retry.
For `TestP3Redelivery`, lose a grant reply, change the capability approval and let the budget expire.
Then send a delayed write after the resource accepts a higher epoch.
Check that the resource rejects it. Also check that it rejects a token from another ledger. Repeat the test without fencing in `TestP3Recovery`.
Check that a conflicting operation cannot start until resolution.

## Delivery order

1. Define provider facts, tenant binding and exclusive acquisition. Pass `TestP3TenantScope` and `TestP3Receipt`.
2. Apply fencing to all transactions and add consistent reads. Pass `TestP3Takeover`, `TestP3Revision`, `TestP3AtomicCommit` and `TestP3ReadView`.
3. Connect scheduling, Temporal grants and recovery. Pass `TestP3Schedule`, `TestP3Redelivery` and `TestP3Recovery`.
4. Check the complete composition through the public Go API in CI.
   Require all rows and `TestP3Admission` for each provider.
   Remove each required fact in turn. Expect refusal with no epoch change, ledger access or dispatch.
   Check submission, receipt retry, snapshot, participant transition and audit with all facts.
   Make sure that P0 through P2 keep their behavior. Only then enable P3.

Extend `runtime/provider/providertest` beside `TestStore` in `provider/providertest/store.go` for provider checks.
Keep adapter tests outside that package.
Before Go changes, update `implementations/architecture.json` and its typed API records under [ADR-122](adrs/adr-122-go-architecture-model.md).
This proposal changes no package, import, exported declaration, policy or published schema.
