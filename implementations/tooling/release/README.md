# Prepared runtime publication

These files are inactive. GitHub does not load workflows from this directory.
All prepared workflow jobs have a false condition.
Do not activate them before OpenRAE/rae#1804.

The maintainer must select the first runtime version and the released SDL version.
The empty manifest sets no first version.
Protect `implementations/go/v*` tags from changes and deletion.
Permit tag creation only by the approved publisher.
Check the existing release destination, environment approvals and runtime credentials.
Do not copy credentials from RAE.
Review each prepared workflow before activation.
Record both candidate commits, dependency evidence, rehearsal results and rollback inputs.
Repeat admission for the exact production candidate.

Supply admission and authorization as separate protected records.
Authorization has `release`, `draft` and `assets` fields.
Copy the exact release identity and complete asset records from admission.
Set `draft` to the required current state.
The release identity includes the numeric release ID, tag and source commit.
The publisher checks all six names, sizes and hashes before mutation.
The authorization source must have the selected approval controls.
An artifact ID alone does not establish approval.
Bind each artifact ID to the admitted run and attempt before activation.
The prepared publication workflow has no caller or approval setting.
Its false condition must stay in place until these inputs are approved.

Use the protected tool with retained `dist` and `evidence` directories:

```sh
releaseevidence publish --admission admission.json \
  --authorization authorization.json --retained-root retained
```

The tool runs no candidate executable and does not rebuild files.
It uploads only missing assets and reads back their bytes before tag creation.
After all uploads, one shared check compares the complete remote names,
recorded asset IDs and bytes before tag creation.
It requires an authoritative tag listing and checks the dereferenced commit.
It repeats the shared check immediately before publication and after publication.
Any uncertain response stops the operation.
Keep the retained bytes and both candidate records after failure.
Retry with the same admitted bytes and the required current draft state.
Use the last admitted runtime and SDL pair for rollback.
Do not change published history.

## File origins

`publisher.sh` and `publisher_test.go` adapt the publisher control and recovery
fixtures from OpenRAE/rae at `94bda4061fb7e426c8e5786a5eea2106626ce449`.
The test source is byte-identical to the pinned tooling module at
`v0.0.0-20261218230446-67d84de8d173` before adaptation:

- `implementations/tooling/release/go-publish.yml`
- `implementations/tooling/go/internal/release/publisher_test.go`

The runtime adaptation adds the shared remote check and fixtures for asset changes
during upload and after tag creation.
Admission also checks a signed statement with six subjects.
Tooling uses separate module locks and leaves the product `go.sum` unchanged.

`publisher.go` and `publisher_authority_test.go` provide runtime command wiring
and separate authorization checks.
`release-please-config.json`, `manifest.json` and `release-please.yml` adapt the
prepared RAE inputs at that revision.
The runtime configuration removes the RAE version-file edit and Node wrapper.
`go-release.yml` adapts the runtime protected admission workflow for production inputs.
It requires the tag, numeric release ID, source SHA and exact artifact IDs.
Predicate and verification use the supplied tag. Verification also uses the release ID and `--launch`.
The predicate has no release-ID field; verification adds that ID only to admission.
The caller and producer names must retain the protected CI identities.
The active builder still uses the rehearsal tag.
At activation, pass the selected production tag to build and check in the same run and attempt.
Supply their exact artifact IDs to the prepared admission workflow.
`go-publish.yml` uses its locked compiler installation and pinned actions.
All upstream files retain the project Apache-2.0 licence.
The [third-party notices](../../../THIRD_PARTY_NOTICES.md) retain these origins.
