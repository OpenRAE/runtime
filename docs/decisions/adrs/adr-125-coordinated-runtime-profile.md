# Coordinated runtime profile

ADR-125

## Status

Proposed. The maintainer can accept this decision at merge.
P3 remains unavailable.

## Context

[ADR-104 section 7](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/adrs/adr-104-runtime-control-plane-architecture.md#7-identity-authorization-and-isolation)
requires a decision before runtime can claim coordination or tenant isolation.
[Coldlight](https://github.com/OpenRAE/rae/issues/1825#issuecomment-6555295922) needs the shared runtime for many tenants and processes.

## Decision

OpenRAE/runtime owns the [P3 contract and verification criteria](../issue-15-coordinated-profile-design.md).
Use the embedded control plane and the Temporal adapter.
Keep one durable ledger per service tenant, target and run.
This scope preserves local claim keys and permits parallel work on independent runs.
The host authenticates callers and selects their permitted scope.

Give one process at a time the right to change a ledger.
Bind each ownership interval to a new durable epoch.
Check that epoch inside every ledger transaction.
A separate lease check leaves time for a change of owner before a write.
A snapshot revision also misses changes to operation records alone.

Let only the current owner schedule work and answer reads from the authoritative store.
This removes the need for a shared cache or a scheduling service.
Keep reservations across takeover because a previous worker can still change an external resource.
Require evidence before release.

## Consequences

A lost connection can delay takeover until the provider releases the lease.
Unknown effects can block conflicting work indefinitely.
An interrupted scheduling pass blocks new work until authorized resolution and can need a new run.
The host must authenticate workers and assign each protected resource to one ledger.
P3 makes no claim after a database restore or failover. New work then needs a new run.
The design adds no service, portable schema or dependency on an SDL change.
Neither the repository split nor the Go port supplies P3.
The existing launch can proceed independently.
