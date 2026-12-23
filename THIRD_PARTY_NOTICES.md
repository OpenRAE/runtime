# Third-party notices

The [extraction manifest](docs/extraction.json) identifies the source files from OpenRAE/rae.
The [source licence](docs/RAE-LICENSE) and [original notices](docs/RAE-NOTICES.md) apply to that source.
The notices also list tools that RAE uses.
These tools do not ship with the command.
The [bootstrap manifest](docs/source-manifest.json) identifies the earlier configuration and decisions.
The [module file](implementations/go/go.mod) and [checksums](implementations/go/go.sum) identify Go dependencies.
Each module keeps its own licence.
The [module notices](implementations/go/THIRD_PARTY_NOTICES.md) contain the terms that the archives and the Go module need.
The [grant records](implementations/tooling/release/license-grants.json) identify the terms of each dependency, tool and file group.

## Runtime verification and release helpers

The release helpers adapt MIT source from OpenRAE/rae tooling version
`v0.0.0-20261218230446-67d84de8d173`, commit `67d84de8d17366c0b25d124ef85662d6ccd7f2bf`.
The [source licence](docs/RAE-LICENSE) and [original notices](docs/RAE-NOTICES.md) remain applicable.
The source paths below also exist in the reviewed reference at
`94bda4061fb7e426c8e5786a5eea2106626ce449`.
Use those original paths and revisions to find author history.
The runtime files are under `implementations/tooling/go/cmd/releaseevidence/`.
Paths that start with `internal/release/` are relative to the upstream tooling Go module.

| Runtime file | Source |
| --- | --- |
| `types.go` | `internal/release/types.go` |
| `artifact_types.go` | `internal/release/types.go` |
| `files.go` | `internal/release/files.go` |
| `archives.go` | `internal/release/archives.go` |
| `process.go` | `internal/release/process.go` |
| `profile.go` | `internal/release/command.go`, `internal/release/admission.go` |
| `files_test.go` | `internal/release/evidence_test.go` |
| `profile_test.go` | `internal/release/profile_test.go` |
| `build.go` | `internal/release/build.go` |
| `sbom.go` | `internal/release/sbom.go` |
| `notices.go` | `internal/release/notices.go` |
| `output.go` | `internal/release/files.go` |
| `packaging.go` | `internal/release/archives.go` |
| `subjects.go` | `internal/release/admission.go` |
| `smoke.go` | `internal/release/smoke.go` |
| `notices_test.go` | `internal/release/notices_test.go` |
| `archive_failures_test.go` | `internal/release/archive_failures_test.go` |
| `verifier.go` | `internal/release/verifier.go` |
| `handoff.go` | `internal/release/handoff.go` |
| `admission.go` | `internal/release/admission.go`, `internal/release/command.go` |
| `publisher.sh` | `implementations/tooling/release/go-publish.yml` |
| `publisher_test.go` | `internal/release/publisher_test.go` |
| `source_sbom_test.go` | `internal/release/evidence_test.go` |
| `admission_test.go` | `internal/release/admission_test.go`, `internal/release/evidence_test.go`, `internal/release/verifier_test.go` |
| `producers_test.go` | `internal/release/admission_test.go`, `internal/release/builder_failures_test.go`, `internal/release/verifier_test.go` |

The runtime adaptations remove SDL packaging, MCP checks and monorepo policy selection.
They retain archive, licence, process, sandbox, verifier, handoff and recovery controls.
Runtime source selection, SDL identity, certificate bindings, policy hashing and authorization are local additions.
`command.go`, `source.go` and `policy.go` provide runtime wiring and policy checks.
The other test files provide runtime fixtures and failure checks.
`source_sbom_test.go` retains SBOM reconciliation cases from the upstream release tests.
`admission_test.go` and `producers_test.go` retain corresponding admission, verifier and handoff controls.
These files combine adapted checks with runtime-specific cases; their names do not imply a byte copy.
`licenses.go`, `license_repository.go`, `consumer.go`, `consumer/main.go.txt` and `licenses_test.go` are local additions.
`main.go`, `sdl.go`, `revision.go`, `corpus.go`, `sdl_test.go` and `boundaries_test.go`
provide the runtime split inputs and fixtures.
`publisher.go` and `publisher_authority_test.go` add separate runtime authorization and command wiring.
The runtime publisher uses one shared check of the complete remote names, recorded IDs and bytes
before tag creation, immediately before publication and after publication.
`publisher_test.go` adds asset change fixtures at both publication boundaries.
`attested_assets_test.go` and `verifier_test.go` add runtime signature fixtures,
including one statement with six subjects and refusals for changed subjects.
`sandbox_build_test.go` uses runtime fixtures and includes the bootstrap script in policy inputs.

The licence list `implementations/tooling/release/blue-oak-v16.json` comes from the [Blue Oak Council](https://blueoakcouncil.org/list).
The publisher declares CC0-1.0 for the same list in the npm package `@blueoak/list`.

Under `implementations/tooling/release/`, `profile.json`, `release-please-config.json`,
`manifest.json` and `release-please.yml` adapt the same upstream paths.
The prepared runtime workflows use local runtime admission, compiler and action settings.
The publisher shell control comes from the upstream `go-publish.yml` listed above.
The runtime configuration removes the RAE version-file edit and Node wrapper.
The prepared manifest is empty and selects no first version.

The [tooling module](implementations/tooling/go/go.mod) and
[its checksums](implementations/tooling/go/go.sum) identify reused public RAE helpers and other Go dependencies.
Tool dependencies have their own terms and do not enter the product through this module.
The tooling locks are separate. This split leaves the product `go.sum` unchanged.
Release executable archives retain the Go licence and all linked module licences and notices.
