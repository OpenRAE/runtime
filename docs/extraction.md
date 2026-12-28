# Runtime extraction record

The original source is [OpenRAE/rae at 67d84de8d173](https://github.com/OpenRAE/rae/tree/67d84de8d17366c0b25d124ef85662d6ccd7f2bf).
The [destination approval](https://github.com/OpenRAE/rae/issues/1893#issuecomment-6649092315) names the public OpenRAE/runtime repository.
The [original inventory](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/issue-1891-runtime-extraction-inventory.json) remains in RAE.

## Read the manifest

[The completed inventory](extraction.json) binds the source tree, module checksums and test inputs.
Each file keeps its path and mode.
The field `blob` identifies the original Git object.
The optional `destination_blob` identifies the object after extraction edits.
The original commit and path identify each file's author history in RAE.
The [licence and notices](../THIRD_PARTY_NOTICES.md) retain the source terms.

The manifest uses SHA-256 over the exact output of `git ls-tree -rz --full-tree` at the source revision.
Each group retains Git order and includes the terminating zero byte for each entry.
The runtime group contains the listed files.
The nine Python reference generators in runtime test data stay in RAE.
The canonical inputs group covers `contracts/` and `implementations/go/internal/parity/testdata/`.
All other source paths stay in RAE.

## Changes at the boundary

The module path changes for runtime packages, the delivery helper and the console worker.
The command linker sets the version in the extracted release package.
API snapshots use the new package paths.
Conformance reports keep the original runtime identifier because it affects the digest.
The checks retain Go visibility rules and the Temporal SDK exception for its required method.
The runtime checker uses the original architecture rules.
The newer SDL checker requires the SDL module itself.

The tests use the same contract, processor, parity and guide inputs from the pinned commit.
The HTTP harness reads the original realization envelope directly from those inputs.
The backend command tests use the combined executable for setup.
The registry retains the 53 runtime and command keys from the source inventory.
The three unmatched HTTP keys have no registered runner in the source.
The original migration corpus and the other runners remain in RAE.

Coverage test executables omit debug metadata to reduce SDK startup reads.
The SDK still computes its checksum over the complete executable.
The process-loss child has a two-minute startup watchdog.
Its 25-second crash-phase timer and ten-second RPC budget stay unchanged.
The positive privacy and assigned-trial fixtures allow 15-second admission, observation, commit and drain budgets.
Their result assertions remain intact.
Production defaults and tests of deadline refusals stay unchanged.

The runtime observer is `github.com/OpenRAE/runtime/implementations/go/internal/runtime/crossingobserve`.
The original RAE proof tools and published observations keep their original identities.
Use the runtime revision for new observer builds.
The [verification and release work](https://github.com/OpenRAE/runtime/issues/14) adds mapping-only paired evidence.
The full upstream machine check still requires the RAE observer package and a common revision.
Mapping success supplies no proof of equivalence.
The private tooling module adapts release helpers under the [origin records](../THIRD_PARTY_NOTICES.md).
It reads product files as data and has separate dependency locks.

Issue 14 updates the indirect product dependency `github.com/grpc-ecosystem/grpc-gateway/v2` from `v2.22.0` to `v2.29.0` in `go.mod` and `go.sum` to fix GHSA-6gx8-r37x-4vw8.

Issue 17 replaces the SQLite driver `modernc.org/sqlite` with `github.com/ncruces/go-sqlite3`.
It also pins a licensed revision of `github.com/nexus-rpc/nexus-proto-annotations`.
The [licence decision](decisions/issue-17-consumer-licenses.md) gives the reasons.
The ledger format and the public Go API stay the same.

## Later SDL changes

Issue 24 applies the runtime changes from OpenRAE/sdl#2175.
That change selected SDL revision `94bda4061fb7e426c8e5786a5eea2106626ce449`.
Evidence uses the backend manifest admitted for the run.
A provider cannot replace that manifest with different content or another contract.
The delivery test uses the experiment evidence contract and JSON media type.
Test inputs use the later SDL revision.
The extraction manifest retains the original source revision and module pin.

Issue 17 selects SDL revision `1a39a27cbb1a4c23e4b1810fdeca27526915a325`.
The module version is `v0.0.0-20261225044039-1a39a27cbb1a`.
This revision contains OpenRAE/sdl#2186, which removes a module with a GPL file.
The command help and the HTTP description use the name OpenRAE, as in SDL.
The comparison tests use the SDL recording for version 0.15.0.

RAE tooling stays at revision `67d84de8d17366c0b25d124ef85662d6ccd7f2bf`.
The crossing check uses that tooling revision for its module and source checks.
The check reads the tool sources and formal specifications at the tooling revision.
The later SDL revision changes only names in one of these specifications.

## Before rehearsal

Compare the original source revision `67d84de8d17366c0b25d124ef85662d6ccd7f2bf`
with the later SDL revision `1a39a27cbb1a4c23e4b1810fdeca27526915a325`.
Compare both revisions with the candidate on `go-cutover`.
Review every change to a listed path, shared fixture, command, dependency or evidence input.
Reconcile those changes and record both revisions before rehearsal.
Do not mirror changes automatically.
The [coordinated cutover](https://github.com/OpenRAE/runtime/issues/60) retires the staged copy in RAE.
Only this repository will publish `raes`.

## Release preparation

Issue 60 selects SDL `v0.16.0` at `0c71352a7cb1ba11be2353f51f4612632ea597d2`
and runtime `0.1.0`. The original extraction remains at
`67d84de8d17366c0b25d124ef85662d6ccd7f2bf`; the previous SDL pin was
`1a39a27cbb1a4c23e4b1810fdeca27526915a325`.
The release profile records the selected module ZIP, go.mod, corpus and schema hashes.
The earlier extraction and later runtime changes remain recorded above.
Release automation adapts SDL's Release Please range helper and workflow from
`ecf81f7edf2d2170a4af147c49b3661c3c7c1512`.
Runtime retains its own build, check, attestation, admission and publication tools.

The comparison from the original revision to the previous SDL pin changes nine
runtime paths. The backend-manifest authority changes and their fixtures are
already present through issue 24; the command and HTTP names are already present
through issue 17. They require no new product change.
From the previous pin to the selected release, runtime code is removed from SDL.
Changes under `contracts/` and `command/authoring` include documentation,
lineage and delivery-assessment evidence, and authoring documentation tests.
The Go admission package also adds exact numeric decoding, constraint composition,
semantic projection and checks of nested model relationships.
These checks require matching snapshot keys and budget references, and unique changed addresses.
The schema hash is unchanged; the embedded corpus hash changes and is recorded
in the release profile. Runtime fixtures stay at the previously reviewed revision.

Recorded console comparisons set both the runtime and SDL linker version to the
recorded `0.15.0`; production builds retain their actual selected versions.
Isolated execution fixtures declare no budget references without budget states.
Both materialization phase models use SDL defaults before provenance comparison.
Terminal operation status uses the union of changed addresses from settlement and the admitted result.

Issue 60 keeps the published resource-budget lifecycle. For budget-backed execution,
service counters project the authoritative concurrency budget at reservation and settlement.
Scheduler progress remains separate. A retained budget hold prevents quiescence and reuse.
Legacy execution services without a concurrency budget keep their own counters.
