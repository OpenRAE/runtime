# Go artifacts and admission

Publication is disabled until [OpenRAE/rae#1804](https://github.com/OpenRAE/rae/issues/1804).
The [design](../../decisions/issue-14-runtime-verification-release-design.md) defines the boundaries.
The private command is `implementations/tooling/go/cmd/releaseevidence`.
Use `bash tools/build-release.sh OPERATION FLAGS` from the repository root.
The script builds the tool with its own locked module dependencies.
Tool dependencies use separate locks.
The product locks include the grpc-gateway security update in the [extraction record](../../extraction.md).
`make lint` compares tidy output for both modules without changing their locks.
It requires Go 1.27.5, Git and Bash.
Build and check also require Linux, bubblewrap and the namespace operations in `smoke.go`.
Verification requires `/usr/bin/gh` and access to GitHub attestations and job results.
Release commands require neither Python nor uv nor a sibling checkout.

## Operations and flags

| Operation | Inputs and result |
| --- | --- |
| `identity` | `--repo-root`, `--candidate-root`, `--release-tag`, optional `--launch`; prints the version and derived SDL identity |
| `build` | Common flags below; creates the six files in new output directories |
| `check` | Common flags; rebuilds from Git objects, compares all files and runs sandbox checks; writes no admission |
| `predicate` | Common flags and `--output FILE`; checks the six files and SDL inputs, then writes a new SLSA v1 predicate; runs no candidate |
| `verify` | Common flags and `--emit-admission FILE`; checks unsigned contents, producers and all six attestations, then writes admission |
| `licenses` | `--repo-root DIRECTORY`; checks the grants for both module locks, the CI tools and the tracked files |
| `publish` | `--admission FILE --authorization FILE --retained-root DIR`; uses retained `dist` and `evidence` files after separate authorization |

Common flags are `--repo-root DIR`, `--candidate-root DIR`, `--source-sha SHA`,
`--release-tag TAG`, `--dist DIR` and `--evidence-dir DIR`.
The two root flags default to `.`. Supply the other common flags explicitly.
The trusted root supplies policy. The candidate root supplies the exact Git commit.
Use a full lowercase 40-character source SHA.
Tags have the form `implementations/go/vX.Y.Z`, with major version 0 or 1.
Development tags, leading zeroes, extra arguments and unknown targets are refused.
Only Linux amd64 with CGO disabled is supported.

Verification also accepts `--release-id ID` and `--launch`.
The release ID must be a positive decimal integer.
Either flag requires an exact released SDL module version.
The predicate command accepts neither flag.
The predicate binds the tag, source, caller, run, attempt, policy and SDL inputs.
Verification adds the release ID to the admission record after it checks the predicate.
It does not add that ID to the signed statement.
Output parents must exist. Predicate and admission files must be new.
Existing output files are never replaced.

The read-only `release-build.yml` workflow accepts no commit input from its caller.
Its candidate checkout and `SOURCE_SHA` use `github.sha` directly.
The build checks the full SHA format and the candidate checkout HEAD.

Verification, release builds and admission require a successful fuzz job on every CI event.
A failed, skipped, cancelled or missing fuzz result blocks these gates.

## Environment

Build, check, predicate and verify read `GITHUB_REPOSITORY`, `GITHUB_WORKFLOW_REF`,
`GITHUB_WORKFLOW_SHA`, `GITHUB_RUN_ID` and `GITHUB_RUN_ATTEMPT`.
The repository must be `OpenRAE/runtime`.
Protected operations require the `ci.yml` caller on `refs/heads/dev` or `refs/heads/main`.
The source SHA must equal the protected workflow SHA.
The workflows also require a protected push and check the event SHA.
Do not use synthetic environment values as evidence of a protected run.

The script sets `GOWORK=off`, `GOENV=off`, `GOTOOLCHAIN=local` and `GOFLAGS=-mod=readonly`.
Child processes use a fixed environment with `CGO_ENABLED=0` and disabled Git configuration overrides.
They can retain home, temporary directory and Go cache, proxy and sum database settings.
Git and GitHub CLI use `/usr/bin/git` and `/usr/bin/gh`.
For a Go process, the command resolves Go once from the configured PATH.
It requires an absolute path, resolves links and checks the file and its directory.
Go must be a regular executable file without write access for its group or all users.
Its directory cannot have write access for all users.
Group write access to directories and links are permitted, as is the CI toolchain in `$RUNNER_TEMP/go/bin`.
Go uses only the checked Go directory and `/usr/bin:/bin` in PATH.
Git and GitHub CLI use exactly `/usr/bin:/bin` in PATH. They do not require Go.
An unsafe or absent Go executable causes the `verifier-unavailable` refusal for Go calls.
Only the verifier subprocess receives `GH_TOKEN`.
Build and verification jobs have no publication credential.
Only the protected attestation job has OIDC and attestation write permissions.
The separate publisher requires the approved runtime credential at activation.
Do not copy credentials from RAE.

## Six files

VERSION is the validated tag without `implementations/go/v`.

| Directory | File | Contents |
| --- | --- | --- |
| `dist` | `runtime-VERSION-source.tar.gz` | Exact Git selection of `implementations/go`, `LICENSE` and `THIRD_PARTY_NOTICES.md` |
| `dist` | `raes-VERSION-linux-amd64.tar.gz` | Executable, project terms, module notices, Go licence and linked module terms |
| `evidence` | `runtime-VERSION-source.tar.gz.cdx.json` | CycloneDX 1.6 source subject, digest, module graph and grants |
| `evidence` | `raes-VERSION-linux-amd64.tar.gz.cdx.json` | CycloneDX 1.6 executable subject, digest, linked dependencies and grants |
| `evidence` | `build-inventory.json` | Runtime and SDL identities, toolchain, flags, locks, action pins, policy, licence decisions, module checksum and smoke results |
| `evidence` | `release-evidence-index.json` | Run identity, policy, archive and sidecar hashes and sizes, executable digest |

No SDL archive, `raes-mcp`, tooling, fixtures or automatic GitHub source download is a release subject.
The admission record contains `release`, `policy`, `sdl` and `assets`.
Each of its six asset records has a filename, byte size and SHA-256.
This includes the index hash, which cannot authenticate itself.
Admission is written through a synced private stage with a no-replace link.
Refusal must leave no admission file or partial stage.
Admission is evidence of checks. Publication requires a separate authorization record.
See the [prepared publication instructions](../../../implementations/tooling/release/README.md).

## Checks and limits

| Check | What it establishes | Limit |
| --- | --- | --- |
| SDL identity | Exact module version, ZIP and metadata sums, RAE revision, corpus and schema hashes | A corpus digest identifies bytes; it is not a corpus version |
| Source and binary | Exact owned Git tree, repeat build with identical executable bytes, linked module identity | Reproducibility does not establish product correctness |
| Sandbox smoke | Version and required command help work in isolation | No live production backend is tested |
| Licences | A permissive grant for each module and tool record, and all recorded notices in the archive | A record is a reviewed decision. It is not proof of authorship |
| Module consumer | An external Go project writes and reads a snapshot. The installed command reads the same ledger | PostgreSQL and Temporal packages compile. The consumer does not connect to these services |
| SBOM and index | Exact subjects, dependency graph, sizes and hashes | Unsigned files do not establish origin |
| Predicate | Source, SDL, policy, workflow and invocation bindings from checked inputs | Predicate output alone has no signature |
| Admission | Successful producers and six verified subjects with matching certificates and predicates | Local fixtures cannot establish GitHub signing readiness |
| Publisher | Separate authority, draft and tag checks, complete remote names, recorded IDs and bytes before tag creation, immediately before publication and after publication | Uncertain service responses stop publication |

Signatures and admission can be observed only on a protected push.
A partial rerun of failed jobs changes the attempt number.
Admission refuses the old producer or file identity. Rerun the whole run.
Identical files can have attestations from earlier attempts.
Admission requires exactly one entry with the current run and attempt in its certificate `runInvocationURI`.
It applies all checks to that entry. Earlier attempts give no authority.
No match, duplicate matches or malformed entries cause refusal.
The selected statement can contain all six subjects.
For each file, require exactly one subject with its name and admitted digest.
Refuse an absent or duplicate subject, or a digest from another file.
Keep the run, attempt and immutable artifact IDs with the retained files.

CI retains mapping-only paired evidence from the runtime observer and pinned RAE mapping tool.
It records distinct revisions and the denied and unsupported cases, with their gaps.
Mapping success does not prove equivalence or complete paired machine verification.
The upstream coordinator still requires the RAE observer package and one common revision.
Do not change observer identities to pass that check.

## Refusals

Known failures print `release evidence refused [CODE]` and return exit status 1.
Invalid command syntax returns 2. Unexpected failures return 70 without captured diagnostics.
Examples include `release-profile-invalid`, `release-path-unsafe`,
`admission-run-identity-mismatch`, `admission-producer-unavailable`,
`admission-subject-digest-mismatch` and `admission-policy-hash-mismatch`.
Missing, extra, changed or foreign files are refused.
Links, unsafe paths, replacements, workspaces and mismatched SDL inputs are refused.
Missing, failed, skipped, cancelled or stale required producers cannot admit files.
Documents are limited to 4 MiB. Verifier output is limited to 1 MiB.
Process cancellation stops child process groups. Candidate execution always requires the sandbox.

## Local dry run

The active CI rehearsal tag is `implementations/go/v0.0.0`.
It grants no release authority and creates no tag.
Run this unsigned rehearsal in a clean Linux checkout with the required sandbox.
Use an existing temporary parent and new output directories.
The exact candidate must contain the release policy files.

```sh
export GOWORK=off GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly
export GITHUB_REPOSITORY=OpenRAE/runtime
export GITHUB_WORKFLOW_REF=OpenRAE/runtime/.github/workflows/ci.yml@refs/heads/dev
export GITHUB_WORKFLOW_SHA=$(git rev-parse HEAD)
export GITHUB_RUN_ID=1 GITHUB_RUN_ATTEMPT=1
stage=$(mktemp -d)
source_sha=$(git rev-parse HEAD)
for operation in build check; do
  bash tools/build-release.sh "$operation" --repo-root "$PWD" \
    --candidate-root "$PWD" --source-sha "$source_sha" \
    --release-tag implementations/go/v0.0.0 \
    --dist "$stage/dist" --evidence-dir "$stage/evidence"
done
```

These synthetic run values permit local unsigned checks only.
This command does not create signatures or admission.
The current reviewed SDL pseudo-version supports preparation, but refuses launch admission.
The prepared production workflow requires a tag, numeric release ID, source SHA and exact artifact IDs.
Both prepared admission jobs have a false condition.
At activation, build and check with the same production tag in the same run and attempt.
The active builder currently uses the rehearsal tag.
At #1804, select the released SDL version and first runtime version, review approval and tag controls,
and repeat admission for the exact production candidate before separate publication authorization.
Recovery uses the same admitted bytes without rebuilding. Keep both candidate records.
