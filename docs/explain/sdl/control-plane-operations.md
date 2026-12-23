# Control-plane recovery operations

Use this guide to check the health of the control plane.
It also covers shutdown, backup, restore, upgrades and recovery.
Follow the existing CP-3, CP-5 and CP-6 lifecycle rules.
They define one recovery state machine.
A failed process cannot tell you if an operation took effect.

Check which profile you use.

- P0 keeps state in memory. It has no durable backup or restore claim.
- P1 uses the local SQLite store on one host. Use the steps below.
- For P2, first stop HTTP admission. Wait for the accepted work to drain.
  Only then use the P1 steps. A custom provider must supply its own equivalent steps.

Give each command the expected target and run scope.
The database path only locates the store. It grants no rights and sets no scope.
Use the operating system account that owns both private directories for the store and backups.
Keep command output, paths and database contents out of run evidence.

The [control-plane conformance suite](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/research/runtime-control-plane/conformance.md)
documents the tested reference compositions, crash boundaries, and explicit
nonclaims. Its process-loss evidence does not establish that a deployment's
external backend matches a restored database.

HTTP configuration rejects empty credentials and empty principal names.
Use valid, distinct HTTP field names for the identity and verification headers.
Neither header can use the name `Authorization`.
By default, the service rejects proxy identities from callers.
Backend and observation errors produce bounded diagnostics.
These omit exception names and text.
If the audit write fails after the planner denies a request, the response still forbids access.
The log contains only a stable error label.
Check audit availability when you see this label.

The [operation supervision decision](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/issue-1348-operation-lifecycle.md)
defines the required separation between stopping admission, requesting backend
interruption and establishing cessation. It is design authority: the current
runtime retains its mutation permit across external calls and can drain without
a bound. Do not infer bounded shutdown or checkpoint resumption from P1/P2.

## Classify recovery before acting

Inspect the operation through the authenticated status API and use only its
durable terminal state and recovery diagnostic:

| Durable result | Meaning | Operator action |
| --- | --- | --- |
| `FAILED` or `CANCELLED` with `runtime.control-plane.recovery-effect-absent` | The admitted effect was observed absent. That observation alone cannot rule out a surviving external worker. | Establish cessation and apply the authored retry/attempt policy before submitting new work with a fresh key. Preserve the original operation. |
| `SUCCEEDED` with `runtime.control-plane.recovery-effect-applied` | Neutral observation established and validated the effect. | Treat the committed snapshot and operation as authoritative. Do not repeat the effect. |
| `INDETERMINATE` with `runtime.control-plane.recovery-effect-unobservable` | The effect could not be established. New effects for the target/run remain quarantined. | Use backend-specific inspection, then create a separately authorized linked resolution operation. Never rewrite the parent or reuse its idempotency key. |

Timeout, request cancellation, process exit, and an operator's expectation are
not evidence of an effect. The parent operation, its claim, timestamps,
commitment, diagnostics, and audit history remain immutable. Administrative
resolution uses the existing `INDETERMINATE_RESOLUTION` child operation and an
operator identity bound to the exact target.

Administrative `ACCEPT_CURRENT_SNAPSHOT` resolution acknowledges a selected
portable state; it does not prove backend cessation, verified cleanup or
permission to repeat effects. A fresh idempotency key or different store/run
identity cannot supply those facts. Required cleanup and clean-state evidence
remain governed by SCE-007; a new trial requires its own admitted allocation.
Keep externally uncertain resources isolated until the applicable guarantees
are established, even when an administrative receipt reports success.

## Health and startup

The public probes are deliberately value-free:

- `GET /health/live` returns `200` with `{"status":"live","reasons":[]}`
  when the HTTP health handler can answer. It does not inspect a backend or
  imply readiness.
- `GET /health/ready` returns `200` only after admission, store validation, and
  startup reconciliation finish. Otherwise it returns `503` and a bounded list
  of stable reason codes.

Neither probe authenticates a caller or appends audit events. Probe output never
contains target, run, actor, operation, timestamp, revision, count, path,
provider, exception, SQL, credential, or snapshot values.

Readiness remains false when startup is incomplete, the owner lease is absent or
lost, or durability is poisoned. It also remains false when shutdown is draining
or complete, or an unresolved indeterminate operation requires recovery. A successful startup
follows this order:

1. Validate trusted composition and the one-worker configuration.
2. Secure the store root and acquire its owner lease.
3. Verify target/run scope, schema, supported migrations, codecs, digests,
   operation claim columns, and SQLite integrity.
4. Load and validate authoritative runtime state.
5. Reconcile admitted operations without replaying unknown effects.
6. Publish derived state, then report ready.

Construction failure is pre-readiness failure. Do not put a partially
initialized control plane behind a ready HTTP listener.

## Stop and drain

Stopping admission does not interrupt work already executing. Current drain can
wait indefinitely on a backend or observer. The supervision design requires
bounded interruption/observation/drain stages, but this runbook does not claim
they are implemented. If the embedder terminates a process, record that loss and
reconcile external effects before reuse. Local process exit or lease release
does not stop a remote job. Never force a second writer into the live store.

Before P1 maintenance or a deployment change:

1. Remove the instance from readiness-based traffic and stop new HTTP/core
   admission.
2. Drain queued and admitted calls, including backend work whose request was
   cancelled but whose worker is still active.
3. Let terminal commit and readback settle. Unknown effects become recovery
   work; do not guess success or cancellation.
4. Close provider resources.
5. Release the owner lease only after provider close succeeds.

The runtime lifecycle and ASGI lifespan implement this order. Do not delete the
owner file, close the store directly from a signal handler, or run maintenance
against a live service. If close cannot be confirmed, retain the lease and fail
closed.

## Check and backup

With the owning runtime stopped and drained, validate a store:

```console
raes runtime store check STORE_DIR --target TARGET --run-scope RUN_SCOPE
```

Create a consistent backup in a private directory:

```console
raes runtime store backup STORE_DIR BACKUP.sqlite3 --target TARGET --run-scope RUN_SCOPE
```

An existing destination is refused. Replace it only as an explicit policy:

```console
raes runtime store backup STORE_DIR BACKUP.sqlite3 --target TARGET --run-scope RUN_SCOPE --replace
```

The operation acquires the same exclusive lease as the runtime, verifies the
exact target/run scope, and uses SQLite's backup API. It then validates the
resulting schema, records, operation claim columns, audit history, payload
digests, and integrity. Last, it synchronizes the private temporary file,
publishes it atomically, and synchronizes its directory. Never copy the main database and `-wal`, `-shm`, or `-journal` files
as an independently meaningful set.

Success and failure output are fixed codes such as
`control-plane-store-backup-succeeded`; paths and provider errors are not
echoed. A backup contains the local store's scope metadata, snapshot revision,
operations, idempotency claims, and audit sequence as one cut. It does not
contain or establish matching external backend state, credentials, TLS/proxy
configuration, or archival experiment evidence. Encryption, retention,
off-host transfer, and target-native backups remain deployment
responsibilities.

## Restore

### Emergency stops after a restore

The [stop journal](../../decisions/issue-6-emergency-stop.md) is in the root ledger.
SQLite restore refuses a backup that is older than the journal in the replaced database.
For a new destination or a PostgreSQL restore, open the ledger with `control.NewWithSupervisor`.
The supervisor compares the journal with the last position that it retained.
It retains the new position after each new owner epoch, so it can refuse a copy from before that owner.
The owner does not open if the supervisor refuses the journal.
The admission flag cannot show which executions stopped.

### Restore the local database

Restore only into an offline destination whose expected target and run scope
are known independently:

```console
raes runtime store restore BACKUP.sqlite3 STORE_DIR --target TARGET --run-scope RUN_SCOPE
```

The tool refuses an existing destination unless you set `--replace`.
Before replacement, it checks and keeps a `pre-restore-*.sqlite3` copy in the private store directory.
It leaves the supplied backup intact.
It copies the backup to a private working database.
It applies only supported transactional migrations to that copy.
It checks the full store and rejects stale SQLite sidecars.
It then publishes the destination atomically and syncs it.

A successful restore does not prove that the external target matches the restored state.
Before you start the service, restore the matching backend state or verify it independently.
If you cannot verify it, keep the service unready.
Follow the steps for an indeterminate result.
Never infer success from the restored snapshot.

After publication, start normally with the same explicit scope. Runtime
admission repeats schema, integrity, codec, lease, and reconciliation checks
before readiness. Preserve the supplied backup and any pre-restore copy until
the deployment's retention policy confirms recovery.

## Upgrade and migration

Use this order for an upgrade:

1. Stop admission, drain, close, and release the owner lease.
2. With the old admitted code, create and verify a pre-upgrade backup.
3. Install the new code.
4. Start with the same explicit target and run scope.
5. Let normal admission acquire the lease, run the supported transactional
   schema migration and validate the store. Then let it reconcile, and only then
   become ready.

Unknown or newer schemas fail without mutation. A failed migration leaves the
old database or transaction authoritative and the service unready; it does not
delete the backup or sanitize history. Downgrade is not a restore procedure.
Use a tested backup plus the corresponding backend-state procedure instead.

All lease waits, drains, SQLite timeouts, backup timestamps, and recovery
timestamps use apparatus wall or monotonic time. SDL timelines, participant
clocks, `TimeRuntime`, and caller-authored scenario time never drive these
operations.

## Deployment responsibilities

The deployment owner must provide TLS termination, proxy identity trust, service
accounts, secret resolution, one-worker process supervision and readiness-based
routing. The owner must also provide private filesystem access, backup
encryption and retention, off-host copies, and backend-native backup or state
alignment. Logs
and health are not audit evidence. The append-only operational audit is not
tamper evidence, participant observation, run provenance, or captured
experiment evidence.

For the underlying invariants and ownership boundaries, see
[Runtime Architecture](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/explain/sdl/runtime-architecture.md) and
[ADR-104](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/adrs/adr-104-runtime-control-plane-architecture.md).
