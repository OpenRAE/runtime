# Runtime verification and release design

[Issue 14](https://github.com/OpenRAE/runtime/issues/14) prepares independent builds.
A protected dry run ends at artifact admission.
Only [the runtime release](https://github.com/OpenRAE/runtime/issues/60) can enable publication.

## Owners and interfaces

Use an adapted copy of the release command in `github.com/OpenRAE/runtime/implementations/tooling/go`.
Go prohibits a direct import of the RAE internal package.
Changes to smoke tests, policy and admission require more than a change of names.
A build script that edits these checks would put the changed Go code outside the normal package checks.

Keep one private main package at `cmd/releaseevidence`.
Keep the `build` and `verify` operations and the atomic handoff.
Give unsigned checks a separate operation with no handoff.
Keep the upstream tests for each retained control.
Remove the MCP protocol, SDL packaging and monorepo policy selection.
Record the source revision, file origins, licence and notices.
Use RAE tooling version `v0.0.0-20261218230446-67d84de8d173` for the initial adaptation.
Review each later change against the pinned source.
A change to the expected module sum requires review before use.

Reuse the public RAE packages for faults, input limits, archive checks and workflow action pins.
Use `x/mod` for Go file syntax, versions and sums.
Use the standard library for process control, hashes, ZIP files and build information.
Run Git at `/usr/bin/git` and GitHub CLI at `/usr/bin/gh`.
For a Go process, resolve Go once from the configured PATH.
Require an absolute path and resolve its links before use.
Require a regular executable file. Reject a file with write access for its group or all users.
Reject a directory with write access for all users.
Permit group write access to directories and a linked Go executable.
This permits the CI toolchain in `$RUNNER_TEMP/go/bin`.
Execute Go at the checked path. Put its directory before `/usr/bin:/bin` in its PATH.
Give Git and GitHub CLI exactly `/usr/bin:/bin` in PATH. They do not require Go.
Use the existing `verifier-unavailable` refusal when Go is not safe or available.
The command has no exported Go API.
The [model](../../implementations/architecture.json) declares both modules and all permitted imports.
The [architecture view](../architecture.md) contains the inline API commitment.
The generated view shows the implemented private package.
The `identity` operation fixes the module proxy and RAE Git sources.
Local tests supply a file proxy and local Git repository through the same adapter.
Build and verification reuse independent SDL derivation.
The model includes the archive and workflow helper imports used by production callers.

## Verification inputs

The model's module list is the only selection authority.
Before CI starts module checks, compare these four sets of directory and module path pairs.

- All tracked regular `go.mod` files from the exact candidate tree.
- The model declarations.
- The expanded verification targets.
- The expanded OSV targets.

Reject duplicates before set comparison.
Reject links, unsafe paths, missing entries, extra entries and path differences.
Use the checked list for Make and CI.
Require a result for each target, including an OSV report.
Keep ARCH-001 as the independent module check.
Caches and downloaded tools have no tracked module entry.

Apply build, format, vet, lint, architecture, tidy, module verification, tests and regression checks to both modules.
The lint target compares tidy output for each module without changing its locks.
Tool dependencies use separate locks.
The product locks include the grpc-gateway security update in the [extraction record](../extraction.md).
Apply the 90% statement floor separately.
Include both modules in CodeQL, Sonar, design acceptance and promotion checks.
Include `tools` in Sonar and classify its Python and shell test files as tests.
Retain the existing race partitions and add tools to the other packages.
Only same-repository `dev` to `main` pull requests add race and mutation checks.
Run bounded fuzz checks in a separate job on every CI event and retain their report.
The current fuzz target uses no downloaded fixtures.
Require complete mutation results at the existing thresholds.
Keep regression tests against the merge base.
Issue 60 approves one exception for the first runtime promotion.
When the merge base is the empty initial `main` commit `7510dac1c77e4e1ccbb7faec28ffe7954c3c4730`,
use the recorded import `1aee4a442f94bc8db707bec835aed1789d673452` for regression and mutation checks.
Require that import to be an ancestor of the candidate and contain the runtime module.
This trusts the imported baseline; it does not establish mutation coverage for unchanged imported code.
All current code still receives full tests, race detection and security checks.
Once `main` contains the runtime, use the normal merge base without this exception.
Use controlled negative fixtures for new interfaces absent from that base.

Keep product conformance, security, PostgreSQL, Temporal and process-loss tests in the existing runtime job.
Require live loopback services, the pinned images and tools, readiness checks and teardown.
Check test results for actual execution of the required cases.
Retain the existing deadlines, coverage flags and SDK checks.
Keep the maintainer gate, metadata checks, workflow tests, Python compatibility and redacted Gitleaks scans.
The organization secret `SONAR_TOKEN` is shared with this repository, as with SDL.
Only `sonar-scan` can read it. This job has no environment restriction.
Run it after runtime checks for pushes to `dev` or `main` and same-repository pull requests.
Do not run it for fork or Dependabot pull requests, or manual runs.
Wait for the quality gate. A scan or quality gate failure fails the job.
The required `sonar` job always runs and checks the scan result.
When a scan is required, only success passes. Otherwise, only a skipped scan passes.
Verification, release builds and admission require successful `sonar` and `fuzz` results.
A failed, skipped, cancelled or missing fuzz result blocks these gates on every event.
Keep title and body guards in separate workflows for pull requests to `dev` and `main`.
Run those guards on opened, edited, synchronize and reopened events, and merge groups.
Branch protection requires the two guard results separately.
Description edits do not restart CI. Only pull request CI runs can cancel earlier runs.
Use SDL's Scorecard workflow and weekly Dependabot groups for Actions and both Go modules.
Dependabot targets `dev` and cannot update the governed `github.com/OpenRAE/rae*` pins.

Use Go 1.27.5 after checks of the reviewed archive size and SHA-256.
Keep `GOWORK=off`, `GOENV=off`, `GOTOOLCHAIN=local` and `GOFLAGS=-mod=readonly`.
In `tools/build-checks.sh`, keep the architecture checker at `9b3146bf4d8a`.
The later checker requires an SDL module.
Keep the other RAE tools at `67d84de8d173`.
Replace the versioned Gitleaks installation with a build from its verified v8.30.1 module.
Check each download's path, exact version, Sum and GoModSum against reviewed values before use.
Build from the verified directory with its locked dependencies.
Refuse missing sums, lock changes and replacements.
Never learn an expected sum from the download under test.

## Crossing evidence

CI can run the RAE mapping command against the runtime observer.
Build `crossingcheck` from the pinned tooling module with its own locks.
Build `internal/runtime/crossingobserve` from the candidate product.
Record both revisions, compiler, dependency lists, binary hashes and input hashes.
Check the hashes again before use.
Extend the exact fixture selection in `tools/fixtures.sh` for CI only.
Include the crossing profiles, relation catalog, three formal source documents and files from `sourcePins`.
Check the pinned tree and selected file hashes.
Keep these files outside both archives.

Run `crossingobserve record` in isolation.
Give its output to `crossingobserve` on standard input.
Save the checked report as `native-reports.json` in a fresh directory.
Run `crossingcheck --repo-root DIR mapping --input-dir IN --output-dir OUT`.
Check the manifest, source and model hashes, report digest, case hashes and counts.
Require exactly `native-status-denied` and `native-status-unsupported`.
Reject integrity or safety findings and deviations from reviewed case results.
Retain the observations, report, cases, manifest and build identities together.
The two refusal cases have no visible events.
Preserve the reported gaps and incompatibilities.
A successful mapping gives no proof of equivalence.

The full paired machine check requires an upstream change.
`prooftool` has no runtime observer input.
The RAE coordinator requires `github.com/OpenRAE/rae/implementations/go/internal/runtime/crossingobserve`.
It compares each executable's `vcs.revision` with the same `base_revision`.
The extracted command fails both conditions.
Do not change build identities to pass this check.
RAE retains machine checks, model ownership and proof admission.

## Release subjects

The profile permits only `OpenRAE/runtime`, `github.com/OpenRAE/runtime/implementations/go` and `raes`.
Use stable `implementations/go/vX.Y.Z` tags with major version 0 or 1 for this module path.
Derive VERSION from the validated tag without the prefix or leading v.
Reject development values, extra flags, leading zeroes and unknown targets.
Linux amd64 with CGO disabled is the only modeled release target with the required host operations.

| File | Required contents or check |
| --- | --- |
| `runtime-VERSION-source.tar.gz` | Exact Git object selection, without archive attributes, of `implementations/go`, `LICENSE` and `THIRD_PARTY_NOTICES.md` |
| `raes-VERSION-linux-amd64.tar.gz` | Only the executable, project notices, Go licence and linked module licences and notices |
| Each archive plus `.cdx.json` | CycloneDX subject name, SHA-256, modules, sums and licences |
| `build-inventory.json` | Source, SDL identity, toolchain, flags, locks, action pins, runner selection, policy and smoke results |
| `release-evidence-index.json` | Candidate, producer, run, attempt, tag, policy, archive and sidecar hashes, sizes and executable digest |

Use the upstream v1 index and inventory formats with required runtime fields in the inventory build inputs.
Derive all six names from trusted policy.
Authenticate the index digest separately to avoid a self-reference.
Record SHA-256 checksums for all six files in the admission record.
Generate installation and recovery instructions from the admitted tag, module path, names and checksums.
Exclude automatic source downloads, fixtures, ignored files, tooling, SDL assets and other executables.

Build `./cmd/raes` from extracted source with `-trimpath -buildvcs=false -mod=readonly` and `CGO_ENABLED=0`.
Set only `-X github.com/OpenRAE/runtime/implementations/go/runtime/release.version=VERSION` in the linker options.
Repeat the build from a fresh extraction.
Require identical bytes in both builds and the extracted executable archive.
Run that executable with `--version`, `--help` and `runtime --help` in separate sandboxes.
Require exit zero and exact `raes VERSION` output for the version check.
Require successful help output for `sdl`, `processor`, `conformance`, `semantic` and `runtime` in the root listing.
Require the runtime help to list `store`.
These checks exercise composition without a live production backend.

## SDL evidence

Build and admission each derive the following values independently.
Admission reads the candidate Git objects from the resolved commit.
Compare the source archive with that tree before use.

1. Parse the product `go.mod` and `go.sum`.
2. Require one direct `github.com/OpenRAE/rae/implementations/go` dependency and its exact selected version.
3. Require both h1 sums for that version and its `/go.mod` entry.
4. Verify the module ZIP and metadata in a clean cache against both sums.
5. Check the full RAE commit against the reviewed version-to-revision binding in the protected profile.
6. Resolve a pseudo-version revision and UTC timestamp against the RAE commit.
7. For a release, resolve the exact RAE module tag to its commit.
8. Check that the module at that commit gives the same version and sums.
9. Read the extracted binary with `debug/buildinfo.ReadFile`.
10. Check its command, main module, Go version, target, CGO setting and linked dependency versions and sums.
11. Recompute both SBOMs with Syft from the verified source and executable.

Use exact Go module queries and the RAE Git metadata for revision checks.
Reject unavailable or ambiguous results.
The tool module has separate locks.
Its dependencies cannot supply the product identity.

Follow the pinned corpus reader for `internal/contract/corpus/data`.
Read at most 64 ordered pieces of at most 262144 hex characters each.
Remove one final newline per piece before decoding.
Hash the concatenated decoded ZIP bytes with SHA-256.
Read the bounded publication entry for `sdl-authoring-input-v1`.
Check its contract ID and exact schema path against the protected profile.
The publication entry uses the repository path `contracts/schemas/sdl/sdl-authoring-input-v1.json`.
The embedded ZIP uses `schemas/sdl/sdl-authoring-input-v1.json`.
Require this exact path relation.
Hash the original `schemas/sdl/sdl-authoring-input-v1.json` member bytes.
Reject missing, duplicate, malformed or excessive inputs.
The processor identifies this supported contract.
Its current publication entry marks it as draft.
This observation is not an admission condition.

| Current dry-run value | Identity |
| --- | --- |
| SDL module version | `v0.0.0-20261225044039-1a39a27cbb1a` |
| RAE commit | `1a39a27cbb1a4c23e4b1810fdeca27526915a325` |
| Embedded corpus ZIP SHA-256 | `bde29a2a248a6b0edcf0782defeb613f645b654a3c1b0328a61ff7ef746c6774` |
| Authoring schema SHA-256 | `e0511a1c123eeaee0552913e36ddf64b3e8528b45652a0918d38fe9b16687b5a` |

RAE supplies no corpus-wide version at this pin.
The ZIP digest identifies the embedded bytes only.
Keep fixture tree IDs and extraction history separate.
Require exact agreement between derived values, inventory, applicable SBOM fields and signed provenance.
Any difference refuses admission.
The launch candidate requires exact released module versions under the [boundary agreement](issue-1891-runtime-repository-boundary.md).
Later runtime releases can retain the same released SDL dependency.

## Authority and data flow

`ci.yml` resolves the event SHA and verifies that exact checkout.
Use the pull request merge SHA or the protected push SHA.
Never substitute a branch tip or regression base.
Use an explicit rehearsal tag fixture without release authority.
Require all applicable CI jobs, including supply chain and compatibility, through direct job dependencies.
The aggregate verify result alone is insufficient.
Keep CodeQL and merge authorization as separate required checks.

Use two local reusable workflows at the same revision after verification.
`.github/workflows/release-build.yml` builds the files and checks them without signatures.
It requests read permissions only.
It accepts no commit input from the caller.
The candidate checkout and `SOURCE_SHA` use `github.sha` directly.
The build checks the full SHA format and the candidate checkout HEAD.
Pull requests and protected pushes call it.
`.github/workflows/go-release.yml` attests and admits the same files.
Only protected pushes call it.
Thus no pull request call contains a job that requests signing permissions.
Pass no inherited secrets.
The release jobs need no Python, uv, sibling checkout or monorepo checkout.
Keep the caller's default at read access.
Only the push call can grant the attestation job OIDC and attestation write permissions.
Reduce all other called jobs to their required read permissions.
Before signing, check the repository, push event, protected ref and exact `dev` or `main` branch in the caller and in `go-release.yml`.
Require the push SHA to equal the protected workflow SHA.
Refuse every other caller for signing and admission.
Use separate runners without shared writable caches.
Disable checkout credential persistence.

The builder produces the six files in a private stage.
Bind transport to the run, attempt and immutable artifact IDs.
Do not accept filenames or executable options from event text.
A pull request checks their unsigned contents and stops.
A protected attester checks the exact file set and hashes without running candidate code.
Use a pinned GitHub attestation action with a SLSA v1 predicate.
Bind the runtime Git commit and SDL module as resolved dependencies.
Include the SDL commit, both sums, contract ID and both SHA-256 values in the SDL dependency metadata.
Bind the workflow identities, invocation, tag and inventory hash.
Derive expected inputs from the protected resolution step.

Admission uses tools and policy from a separate protected workflow checkout.
Hash the exact profile separately.
Compute the tooling policy SHA-256 over a sorted list of fixed paths and their SHA-256 values.
Use one UTF-8 line per file with lowercase digest, two spaces, path and LF.
Include `ci.yml`, both reusable workflows, toolchain lock, bootstrap script and tooling module locks.
Reject missing files or mutable action references.
This replaces the unavailable monorepo policy documents.

Use `gh attestation verify` for every file with the expected repository, signer workflow, source and signer digests.
Check GitHub's issuer, protected ref, caller and reusable workflow identities, run ID and attempt.
Select exactly one verifier entry whose certificate `runInvocationURI` equals the current run and attempt.
Other attempts give no authority. Refuse absent or duplicate matches and malformed entries.
Apply all certificate, producer, subject and predicate checks to the selected entry.
Check the authenticated subject names, hashes, predicate type and dependencies.
One signed statement can contain all six subjects.
For each file, require exactly one subject with its name and admitted digest.
Refuse an absent or duplicate subject, or a digest from another file.
Keep the certificate revision and candidate commit distinct.
Refuse missing, skipped, failed, cancelled, stale or unavailable producers.
The active workflow has no publication job or publication handoff.

```mermaid
flowchart LR
    Git[(Runtime Git)] -->|commit and locks| V
    RAE[(RAE modules and pinned fixtures)] -->|verified inputs| V
    subgraph Read only
        V[Resolve and verify] -->|checked SHA and module pins| B[Build]
        V -->|native reports| M[RAE mapping tool]
        M -->|cases and limitations| W[(CI evidence)]
        B -->|extracted executable| S[Isolated smoke process]
        S -->|bounded results| B
        B -->|archives and evidence| D[(Run artifacts)]
    end
    D -->|six subjects| T
    subgraph Protected signing job
        T[Attest] -->|signed statements| A[(GitHub attestations)]
    end
    Git -->|protected tools and policy| C
    RAE -->|verified SDL bytes| C
    D -->|untrusted bytes| C
    A -->|provenance| C
    subgraph Protected read only job
        C[Admit] -->|decision and hashes| E[(Admission record)]
    end
    E -.->|after launch approval| P[Separate publisher]
    P -.->|tag and exact assets| G[(Runtime GitHub release)]
```

```mermaid
stateDiagram-v2
    [*] --> Resolved
    Resolved --> Verified
    Verified --> Built
    Built --> UnsignedChecked: pull request
    UnsignedChecked --> [*]
    Built --> Attested: protected push
    Attested --> Admitted
    Admitted --> [*]: dry run
    Admitted --> Authorized: future approval
    Authorized --> DraftChecked: upload and read back
    DraftChecked --> Tagged
    Tagged --> Published: exact asset set, IDs and bytes checked again
    Tagged --> Tagged: resume with identical bytes
```

Any failed check stops the transition.
Discard incomplete private stages.
Keep published evidence immutable.

## Systems security engineering

| Asset and boundary | Threat | Control | Residual risk and verification |
| --- | --- | --- | --- |
| Source and tools at download | Substitution | Reviewed sums, clean cache, exact commits | A bad approved pin remains possible. Check ToolSum. |
| Candidate at parser | Injection or resource exhaustion | Bounded strict JSON, typed inputs, fixed argument lists | New formats require review. Check BadInput. |
| Files at extraction | Escape or replacement | Archive checks, held regular descriptors, no links, private roots and size limits | Host compromise remains possible. Check Escape. |
| Runner at execution | Data theft or surviving child | Required bubblewrap namespaces, no network, read-only binary, private temporary files, no capabilities or nested user namespaces | Kernel isolation remains necessary. Check Sandbox. |
| Credentials at job boundary | Token theft | Minimal environment, fixed diagnostics, read token only for the verifier subprocess | Protected runner trust remains necessary. Check NoSecrets. |
| Observations at model input | False proof | Fresh inputs, pinned consumer, explicit findings | Visibility remains partial. Check Mapping. |
| Release at transport | Replay or substitution | Independent policy, signed subjects, atomic handoff and readback | Service loss can stop recovery. Check Replay and Retry. |

Keep the 4 MiB document limit and the 1 MiB verifier output limit.
Keep upstream process groups, cancellation, timeouts, output bounds and descendant cleanup.
Use fixed refusal codes without raw inputs or captured diagnostics.
Unexpected command failures retain exit status 70.
Never run a candidate without the sandbox.

## Guardrail-to-test checklist

These test groups define the required controls.
Local fixtures establish refusal behavior; CI and protected runs supply the live evidence.
Each row names a negative fixture and a valid control.
Require the intended failure at the named boundary.
A setup error, skipped test or mock call supplies no evidence.

| Guardrail and boundary | Negative test | Valid test and expected effect |
| --- | --- | --- |
| ADR-106 tool admission | ToolSum changes size, pin or either sum | LockedBuild builds only verified tools |
| ARCH-001 and module selection | LostModule adds a nested module or drops an OSV target | BothModules reports every lane for each eligible module |
| Promotion and merge | ForeignHead uses a fork or stale approval | CurrentHead retains exact review and promotion rules |
| Candidate and CI | WrongRun substitutes a base SHA or skips a producer | ExactRun builds only the verified commit |
| Credential isolation | NoSecrets probes child environment, logs and PR permissions with sentinels | ProtectedPush signs only in the isolated job |
| Profile and arguments | BadInput injects duplicate keys, flags, shell text or unknown targets | StableTag selects one fixed build |
| Archive containment | Escape uses traversal, links, special files or duplicate names | ExactTree extracts only owned files |
| Owned identity | ForeignAsset swaps repository, binary, licence, release ID or tag | RuntimeOnly accepts exactly six files |
| Dependency isolation | Substitute adds a replacement, workspace or altered contract member | SameSDL rebuilds two runtime revisions with one SDL pin |
| Launch eligibility | PseudoLaunch supplies a pseudo-version | ReleasedSDL accepts the exact released module |
| Consumer and sandbox | Sandbox probes network, host files, timeout, overflow and missing isolation | ExtractedCLI checks real help, version and rebuilt bytes |
| Runtime readiness | MissingService removes each fixture or skips a required test | LiveFixtures exercises PostgreSQL, Temporal and process loss |
| Runtime authority | BadBearer attempts proxy fallback or foreign scope | ScopedCaller retains existing HTTP authorization |
| Paired evidence | Mapping changes a case, model hash or integrity result despite zero exit | NativeCuts preserves both observed limitations |
| Provenance | Replay changes signer, attempt, subject, SBOM or SDL metadata | SignedSet checks all six subjects, including one statement with six subjects |
| Interrupted writes | PartialStage interrupts the handoff or supplies a foreign path | FreshStage leaves no partial authorization and retries safely |
| Retained-stage compatibility | Retry changes a retained byte or an existing tag | Resume reads back identical assets and adds only missing files |

## Activation and compatibility

The active production workflows are in `.github/workflows/`.
The root Release Please configuration selects runtime `0.1.0` with SDL `v0.16.0`.
Release Please creates an untagged draft after its release PR merges on protected `main`.
Its caller runs runtime CI with the exact source SHA and selected tag.
The native producer names include the `release-go` prefix for this caller.
The private command embeds `publisher.sh` from its own package directory.
Predicate and verification use the supplied tag; verification also receives the release ID and `--launch`.
The predicate command accepts neither option. The numeric ID is added only to admission after signature checks.
Use the Go release type, runtime package name, component `implementations/go`, separator `/` and version prefix `v`.
Keep drafts enabled and forced tag creation disabled.
Do not edit product version code.

[Issue 60](https://github.com/OpenRAE/runtime/issues/60) governs the first runtime release.
The tag rules protect `implementations/go/v*` against changes and deletion, as in SDL.
The publisher uses the runtime repository token on protected `main`.
Record both candidate commits, dependency evidence, rehearsal results and rollback inputs.
Repeat admission for the exact production candidate.
Require separate authorization bound to the draft ID, tag, commit and complete admitted set.
The workflow opens a back-merge PR only after publication succeeds.

Only the publisher has repository contents write access for publication.
It checks the numeric release ID, draft state, tag, target SHA and hashes without executing candidate code.
Upload only missing admitted assets to the approved runtime draft.
Read back every byte before tag creation.
Use one shared check of the complete remote names, recorded asset IDs and bytes.
Run it after all uploads and before tag creation.
Require an authoritative reference listing to establish tag absence.
Create the tag only at the admitted SHA.
Verify the fully dereferenced commit for a new or existing tag.
Stop on uncertain responses.
Repeat the shared check immediately before publication.
Publish the verified draft and repeat the shared check after publication.
Refuse conflicting assets and tags.
Recover from the retained set without rebuilding.
Suspend publication on failure and retain both candidate records.
Use the last admitted pair for rollback without rewriting history.

The split preserves product commands, APIs, schemas, authentication, persistence, deadlines and parity constants.
No other platform, registry or service enters the design.
No new ADR is necessary.
The existing split and release decisions already assign these responsibilities.

## Sources

- RAE [ADR-106](https://github.com/OpenRAE/rae/blob/1a39a27cbb1a4c23e4b1810fdeca27526915a325/docs/decisions/adrs/adr-106-developer-package-and-artifact-management.md) and [ADR-107](https://github.com/OpenRAE/rae/blob/1a39a27cbb1a4c23e4b1810fdeca27526915a325/docs/decisions/adrs/adr-107-artifact-promotion-and-release-admission.md)
- RAE [verification](https://github.com/OpenRAE/rae/blob/1a39a27cbb1a4c23e4b1810fdeca27526915a325/docs/decisions/issue-1801-verification-entrypoints-design.md) and [release design](https://github.com/OpenRAE/rae/blob/1a39a27cbb1a4c23e4b1810fdeca27526915a325/docs/decisions/issue-1802-go-release-design.md)
- Pinned [observer identity checks](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/implementations/tooling/go/internal/researchcapture/crossing_build.go#L9-L32) and [mapping consumer](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/implementations/tooling/go/cmd/crossingcheck/mapping.go#L138-L198)
- [Go modules](https://go.dev/ref/mod) and [debug/buildinfo](https://pkg.go.dev/debug/buildinfo)
- GitHub [attestations](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations) and [reusable workflows](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows)
- [Release Please manifests](https://github.com/googleapis/release-please/blob/main/docs/manifest-releaser.md) and [CycloneDX 1.6](https://cyclonedx.org/docs/1.6/json/)

## Test inputs

Package tests use local Git repositories and a file module proxy.
The candidate has the runtime module path and version symbol.
Its command supplies the required version and help output.
Build and check use the same source adapter for dependency downloads and rebuilds.
The protected production adapter fixes the public proxy and RAE Git source.
The workflow builds and checks the full product with an empty module cache.
Package tests check the script tools and build the fixture with a restricted PATH.
Use `RAES_REQUIRE_SANDBOX=1` to fail when isolation is absent.
The command cancels child process groups on SIGINT and SIGTERM.

## Command details

The changes stay in the existing private command package.
No product interface or package boundary changes.

The protected signing job runs `predicate` with the build flags and `--output PATH`.
The parent directory must exist. The output file must be new.
This operation reads the candidate Git objects and verifies the SDL locks.
It checks the six file names, sizes and hashes against the index.
It does not build or execute candidate code.
The `releasePredicate` function defines the exact SLSA v1 predicate.
It binds the caller, run, attempt, tag, policy and inventory hash.
Its two resolved dependencies identify the runtime commit and the SDL module.
The SDL dependency annotations contain the full reviewed SDL identity.
The workflow must use this output as its predicate input.

The `verify` operation repeats the unsigned build and sandbox checks.
It derives SDL identity from Git lock blobs before it reads the release index.
It checks each file with `/usr/bin/gh attestation verify`.
Parse the verifier array under one rule. Retain the strict JSON and output limits.
Select one entry by the exact current run invocation URI before checking its authority.
It checks both certificate digests, the source ref, caller, signer and run invocation.
It checks the signed predicate against the predicate from protected inputs.
It requires successful build, check and attestation jobs for the same run attempt.
It checks all file hashes again before it writes the admission record.
The admission record contains release identity, policy, SDL identity and six file records.
A synced private file is linked to a new output name.
An existing output file is never replaced.
A release ID or `--launch` requires a released SDL module version.

The tooling policy hash uses sorted path names and one line per file.
Each line has the lowercase SHA-256, two spaces, the path and LF.
The policy map retains each file hash and adds `tooling_sha256` for this combined hash.
