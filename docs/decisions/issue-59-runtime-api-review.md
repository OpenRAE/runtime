# Runtime API surface review

[Issue 59](https://github.com/OpenRAE/runtime/issues/59) asks for a review of the runtime API surface.
This report compares the surface with Google API and Go guidance.
It changes no runtime behavior, published schema or consumer contract.

## Result

The main boundaries agree with the accepted designs.
The review found four defects and 11 design improvements.
No finding shows a path around authentication, authorization, or actor, target and run binding.
Four separate issues contain the defects: [#62](https://github.com/OpenRAE/runtime/issues/62), [#63](https://github.com/OpenRAE/runtime/issues/63), [#64](https://github.com/OpenRAE/runtime/issues/64) and [#65](https://github.com/OpenRAE/runtime/issues/65).

The first release makes source changes more expensive.
Decide Findings 7 and 8 before [#60](https://github.com/OpenRAE/runtime/issues/60) publishes the module.

## Reviewed revisions

| Source | Revision |
| --- | --- |
| Runtime repository, `dev` branch | [`bdb0e10c0590532b0a3c27ba0c671d9b71d425ef`](https://github.com/OpenRAE/runtime/commit/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef) |
| Pinned SDL module | `v0.0.0-20261219173708-94bda4061fb7` |
| Python reference for HTTP | `OpenRAE/rae` commit `98e50ccc89f9aa38a9c9d2dbbc26adaa8e1f8429` |
| Accepted transport design | [rae#1797](https://github.com/OpenRAE/rae/issues/1797), at merge commit `fee0769ed765f8b38b9286a14a4a72f96fe4508f` |
| [Google AIPs](https://google.aip.dev/) | Read on 2026-12-23. The source repository was at `b78e92a9bfdaa03013e32325ba84068ebc570cd8`. |
| [Go Style Guide](https://google.github.io/styleguide/go/guide) | `4e404ae582e2c61ab88d5ae137afe96c4835ad38`, read on 2026-12-23 |
| [Go Style Decisions](https://google.github.io/styleguide/go/decisions) | `7019387885485a3927dfffd16fc0298c1a18a257`, read on 2026-12-23 |
| [Go Style Best Practices](https://google.github.io/styleguide/go/best-practices) | `9d7ce97386f88b7e2c8257123425e65f60b49789`, read on 2026-12-23 |

The Go guidance revisions are the last change to each file in `google/styleguide`.

## Method and limits

- The inventory comes from the Go source, the route table, the OpenAPI document and the command registry.
- A temporary test sent requests through the real HTTP handler with a synthetic target and a memory store. The test is not in this change.
- The test supports Findings 1, 3 and 4. The other findings come from the source.
- The review did not use a deployed service, a PostgreSQL server or a Temporal server.

**High** means that correct operation gives a wrong result to a client.
**Medium** means that a failure, a configuration or the first release needs attention.
**Low** means that the API works, but is harder to use or maintain.

## How the guidance applies

ADR-121 puts published contracts before style rules.
This review uses the same order.

- **HTTP**: The AIPs are written for Google APIs with Protocol Buffers. This review uses their network principles, not their exact syntax.
- **Go**: The Style Guide is canonical and normative. Style Decisions are normative. Best Practices are advice.
- **Command line**: AIPs do not apply to commands. Go guidance applies to the libraries, contexts and errors behind each command.
- **MCP**: This repository publishes no MCP server or tool. The SDL repository owns `raes-mcp`. AIP route and resource rules do not apply to MCP tools. Its error, input and compatibility review belongs to [rae#2153](https://github.com/OpenRAE/rae/issues/2153).

## Inventory and coverage

### Go packages

The module path is `github.com/OpenRAE/runtime/implementations/go`.
The review covers all 14 public packages. [Exported Go names](#exported-go-names) lists each exported name.
The [exact API snapshots](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/architecture-api/runtime) hold the signatures at the same commit.
The last column lists the public packages and executable that import each package. It excludes internal packages and tests.

| Package | Responsibility | Functions | Interfaces | Other types | Constants and variables | Concrete methods | Consumers |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `runtime/archive` | Local materialization archive | 1 | 0 | 1 | 0 | 4 | `runtime/conformance` |
| `runtime/command` | Combined `raes` command tree | 2 | 0 | 0 | 0 | 0 | `cmd/raes` |
| `runtime/conformance` | Runtime conformance runner | 4 | 4 | 20 | 0 | 4 | None |
| `runtime/control` | Runtime owner, operations, participants, runs and experiments | 28 | 42 | 79 | 15 | 4 | `runtime/httpapi`, `runtime/conformance` |
| `runtime/execution` | Bounded local calls and worker delivery ports | 1 | 4 | 7 | 5 | 0 | `runtime/control`, `runtime/httpapi`, `runtime/provider`, `runtime/temporal` |
| `runtime/experiment` | Experiment coordination and records | 3 | 10 | 12 | 0 | 0 | `runtime/control`, `runtime/provider` |
| `runtime/httpapi` | HTTP adapter | 2 | 0 | 6 | 3 | 2 | None |
| `runtime/profile` | Closed profiles P0 to P3 and capability facts | 5 | 0 | 7 | 26 | 1 | `runtime/control`, `runtime/httpapi`, `runtime/provider`, `runtime/provider/providertest`, `runtime/store` |
| `runtime/provider` | Store and lease ports, records and claims | 14 | 8 | 21 | 11 | 0 | `runtime/control`, `runtime/conformance`, `runtime/provider/providertest`, `runtime/store` |
| `runtime/provider/providertest` | Exported store test suite | 1 | 0 | 0 | 0 | 0 | None |
| `runtime/release` | Executable version | 1 | 0 | 0 | 0 | 0 | `cmd/raes`, `runtime/httpapi` |
| `runtime/result` | Admission of backend results | 3 | 2 | 1 | 0 | 0 | `runtime/control` |
| `runtime/store` | Memory, SQLite and PostgreSQL ledgers | 6 | 1 | 1 | 0 | 0 | `runtime/command`, `runtime/control`, `runtime/conformance` |
| `runtime/temporal` | Temporal delivery and workers | 5 | 3 | 4 | 0 | 1 | None |

`control.ControlPlane` has 48 methods:
`RegisterPlannerProducedPlan`, `MixedControlPlanningAdmission`, `WorkerAuthority`, `IsPlannerAuthorized`, `Submit`, `SubmitInject`, `DeliverParticipantInject`, `InvokeParticipantDelivery`, `InjectOccurrence`, `InjectOutcome`, `InjectCorrelation`, `InjectResult`, `InjectArtifact`, `InjectDelivery`, `InjectCapture`, `DeliverParticipantDirectedView`, `RecordParticipantControl`, `RecordParticipantOutcome`, `DispatchParticipantControlEffects`, `DispatchParticipantCancellation`, `ParticipantCancellationStatus`, `SuperviseOperation`, `SubmitOperationControl`, `ControlResponse`, `StopAdmission`, `ResolveIndeterminateOperation`, `ResolveBackendAbsence`, `OpenRun`, `Run`, `RetireRun`, `AdmitExperiment`, `AdvanceExperiment`, `CancelExperiment`, `ExperimentResults`, `ExperimentRecords`, `AssignTrial`, `IngestTrialOutcome`, `AssignedTrialControl`, `AdvanceTrial`, `BindAssignedTrial`, `BindSequence`, `AdvanceSequence`, `Operation`, `Snapshot`, `TransitionParticipant`, `ParticipantExecutionState`, `Audit`, `Close`.

Packages below `internal/` and the main package `cmd/raes` have no importable public API.

### Consumer declarations

These interfaces are ports that a host or backend implements:

- `control`: `Authority`, `Identity`, `ObservationProvider`, `Pacer`, the resolver and transformer interfaces, `MixedTransitionEvaluator`, `MaterializationArchivePublisher`, `AugmentationContentCompiler` and the trial service interfaces.
- `provider`: `Store`, `AtomicStore`, `OperationChangeReader`, `LeaseProvider`, `OwnerLease` and `OwnerBinding`.
- `execution`: `Adapter` and `Dispatcher`.
- `experiment`: `Host`, `Journal`, `AtomicJournal`, `Archive`, `EvidenceReader`, `OwnerCaller` and `OutcomeVerifier`.
- `result`: `EvidenceResolver` and `WorkflowStepEvidenceResolver`.
- `conformance`: the four harness interfaces.

The SDL module declares the backend interfaces, the generated contract types, faults and authoring commands.

### Route inventory

The review covers all 43 described routes.
`GET /openapi.json` is also available without authentication and contains no runtime state.
The status column gives the values in the OpenAPI document, not all possible values. See Finding 5.

| Route | Admitted roles | Request body or query | Success model | Declared statuses |
| --- | --- | --- | --- | --- |
| `GET /apparatus/operational-summary` | Backend, operator, auditor | None | JSON object with any members | 200 |
| `POST /execution/stop` | Operator | None | No body | 204, 404, 409, 503 |
| `GET /health/live` | None | None | Not specified | 200 |
| `GET /health/ready` | None | None | Not specified | 200 |
| `POST /injects/deliver` | Backend, operator | `ParticipantInjectApplicationModel` (inline) | `ParticipantInjectDeliveryReceiptModel` | 200, 403, 409, 413, 422 |
| `POST /injects/trigger` | Backend, operator | `InjectTriggerRequestModel` (inline) | `OperationReceiptModel` | 200, 409, 413, 422 |
| `POST /operations/evaluation` | Backend, operator | `EvaluationPlanModel` | `OperationReceiptModel` | 200, 409, 422 |
| `POST /operations/orchestration` | Backend, operator | `OrchestrationPlanModel` | `OperationReceiptModel` | 200, 409, 422 |
| `POST /operations/provisioning` | Backend, operator | `ProvisioningPlanModel` | `OperationReceiptModel` | 200, 409, 422 |
| `GET /operations/{operation_id}` | Backend, operator, auditor | None | `OperationStatusModel` | 200, 404, 422 |
| `POST /operations/{operation_id}/absence-resolution` | Operator | `_AbsenceResolutionRequest` | `OperationReceiptModel` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/controls` | Operator | `BackendOperationControlModel-Input` | `BackendOperationControlModel-Output` | 200, 404, 409, 422, 503 |
| `GET /operations/{operation_id}/controls/{control_id}` | Backend, operator, auditor | None | `BackendOperationResponseModel-Output` or `null` | 200, 404, 409, 422, 503 |
| `GET /operations/{operation_id}/inject-artifacts/{artifact_id}` | Backend, operator, auditor | None | Not specified | 200, 404, 422 |
| `GET /operations/{operation_id}/inject-capture` | Backend, operator, auditor | None | `InjectCaptureResult` | 200, 404, 422 |
| `GET /operations/{operation_id}/inject-correlation` | Backend, operator, auditor | None | `InjectOccurrenceCorrelationModel` | 200, 404, 422 |
| `GET /operations/{operation_id}/inject-delivery` | Backend, operator, auditor | None | `ParticipantInjectContentModel` | 200, 404, 422 |
| `GET /operations/{operation_id}/inject-occurrence` | Backend, operator, auditor | None | `InjectOccurrenceModel` | 200, 404, 422 |
| `GET /operations/{operation_id}/inject-outcome` | Backend, operator, auditor | None | `InjectOccurrenceOutcomeModel` | 200, 404, 422 |
| `GET /operations/{operation_id}/inject-result` | Backend, operator, auditor | None | `AssociatedArtifactManifestModel` | 200, 404, 422 |
| `GET /operations/{operation_id}/invocation` | Backend, operator, auditor | None | `BackendOperationRequestModel` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/invocation/controls/{control_id}` | Backend, operator | None | `ControlDeliveryGrant` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/invocation/grant` | Backend, operator | `_GrantRequest` | `InvocationGrant` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/invocation/indeterminate` | Backend, operator | `BackendOperationBindingModel-Input` | `OperationStatusModel` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/invocation/observations` | Backend, operator | `BackendOperationControlModel-Input` | `ControlDeliveryGrant` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/invocation/responses` | Backend, operator | `BackendOperationResponseModel-Input` | `OperationStatusModel` | 200, 404, 409, 422, 503 |
| `GET /operations/{operation_id}/participant-cancellation` | Backend, operator, auditor | None | `ParticipantCancellationStatus` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/participant-cancellation/dispatch` | Operator | None | `ParticipantCancellationStatus` | 200, 404, 409, 422, 503 |
| `POST /operations/{operation_id}/resolution` | Operator | `_IndeterminateResolutionRequest` | `OperationReceiptModel` | 200, 403, 404, 409, 422 |
| `GET /participant-executions/{execution_scope_ref}` | Backend, operator, auditor | None | `ParticipantExecutionServiceStateModel` | 200, 404, 422 |
| `POST /participant-executions/{execution_scope_ref}/control` | Backend, operator | `_ParticipantExecutionControlBody` | `OperationReceiptModel` | 200, 409, 422 |
| `GET /participants/{participant_address}/context` | Backend, operator, auditor | Query: `view_ref` (required), `episode_id`, `derivation_basis_ref`, `payload_ref` | `ParticipantContextViewModel` | 200, 403, 404, 409, 422 |
| `POST /participants/{participant_address}/control-occurrences` | Backend, operator | One of: `approval`, `cancellation`, `denial`, `external-direction`, `handoff`, `intervention`, `override`, `proposal` | `OperationReceiptModel` | 200, 400, 409, 422 |
| `POST /participants/{participant_address}/episodes/initialize` | Backend, operator | `_ParticipantInitializeBody`, optional or `null` | `OperationReceiptModel` | 200, 409, 422 |
| `POST /participants/{participant_address}/episodes/reset` | Backend, operator | `_ParticipantResetBody`, optional or `null` | `OperationReceiptModel` | 200, 409, 422 |
| `POST /participants/{participant_address}/episodes/restart` | Backend, operator | `_ParticipantRestartBody`, optional or `null` | `OperationReceiptModel` | 200, 409, 422 |
| `POST /participants/{participant_address}/episodes/terminate` | Backend, operator | `_ParticipantTerminateBody`, optional or `null` | `OperationReceiptModel` | 200, 400, 409, 422 |
| `GET /participants/{participant_address}/episodes/{episode_id}/history` | Backend, operator, auditor | None | `ParticipantHistoryViewModel` | 200, 403, 404, 409, 422 |
| `GET /participants/{participant_address}/status` | Backend, operator, auditor | None | `ParticipantStatusViewModel` | 200, 403, 404, 409, 422 |
| `POST /runtime/progress` | Backend, operator | `RuntimeSequenceReference` | JSON string | 200, 404, 409, 422, 503 |
| `GET /snapshot` | Backend, operator, auditor | None | `RuntimeSnapshotEnvelopeModel` | 200 |
| `POST /workflows/reconcile-timeouts` | Backend, operator | None | `OperationReceiptModel` | 200, 409 |
| `POST /workflows/{workflow_address}/cancel` | Backend, operator | `WorkflowCancellationRequestModel`, optional or `null` | `OperationReceiptModel` | 200, 409, 422 |

An omitted optional body has the same meaning as `null`. The route then uses its default values.
`GET /operations/{operation_id}/controls/{control_id}` returns `null` when the control exists but has no response.
It also returns `null` for an unknown control of a supervised operation.

The roles are the transport check only. The [authorization contracts](#authorization-contracts) give the later core checks.
Authentication uses a bearer token, or identity headers from a trusted proxy.
A bad bearer token does not cause use of the proxy headers.

### Commands

| Command | Arguments and options | Owner |
| --- | --- | --- |
| `raes` | `--version`, `-V`, `--log-level`, `--install-completion`, `--show-completion`, `--help` | Runtime |
| `raes runtime store check` | `STORE_PATH --target TEXT --run-scope TEXT` | Runtime |
| `raes runtime store backup` | `STORE_PATH BACKUP_PATH --target TEXT --run-scope TEXT [--replace]` | Runtime |
| `raes runtime store restore` | `BACKUP_PATH STORE_PATH --target TEXT --run-scope TEXT [--replace]` | Runtime |

The SDL module supplies the other commands. This repository publishes them in the combined executable.
Each command also has `--help`, which prints usage on standard output and returns 0.

| SDL command | Arguments and options |
| --- | --- |
| `raes sdl format` | `PATH [--write] [--check]` |
| `raes sdl resolve` | `PATH [--lockfile PATH]` |
| `raes sdl verify-imports` | `PATH` |
| `raes sdl publish` | `PATH [--output-dir PATH] [--signer-id TEXT] [--private-key PATH]`. The default output directory is `dist`. |
| `raes semantic parse`, `validate`, `normalize`, `resolve`, `compile`, `inspect`, `conformance` | `SOURCE [--contract TEXT] [--output human or json] [--migration-policy reject or accept]`. The defaults are `sdl-yaml/v1`, `human` and `reject`. |
| `raes semantic transform` | The same arguments, and the required option `--transform canonical or format` |
| `raes processor manifest` | None |
| `raes processor plan` | `SDL --format json [--manifest PATH]` |
| `raes processor reconcile` | `BASELINE CANDIDATE --format json [--manifest PATH]` |
| `raes processor satisfiability` | `SDL [--profile TEXT]`. The default is `raes-finite-domain-satisfiability-v1`. |
| `raes processor exploit-path` | `INPUT_JSON [--profile TEXT]`. The default is `raes-exploit-path-analysis-v1`. |
| `raes conformance processor` | `[--feature TEXT]... [--manifest PATH] [--format json or text]`. The default format is `json`. |
| `raes conformance backend` | `[--profile TEXT] [--fixtures-root PATH] [--profiles-root PATH] [--format json or text]`. The defaults are `orchestration-evaluation` and `json`. |

The runtime-owned paths give these outputs:

| Path | Output | Exit code |
| --- | --- | --- |
| `--version`, `-V` | `raes` and the release version on standard output. A build without a release version prints `raes 0.0.0+unknown`. | 0 |
| `--help` for the root or a group | Usage, options and command names on standard output | 0 |
| No arguments | The root help on standard output | 2 |
| Unknown command, unknown option or incorrect log level | Usage and one `Error:` line on standard error | 2 |
| `--show-completion` | A completion script on standard output, for Bash, Zsh, Fish or PowerShell | 0 |
| `--install-completion` | The installed path on standard output. The command writes a completion file or a shell profile. Bash and Zsh also get a new line in their startup file. | 0 |
| Completion for an unsupported shell, or a failed installation | One line on standard error | 1 |
| Completion request through `_RAES_COMPLETE` | Output for the selected shell protocol. The generated scripts get one candidate on each line. The older Zsh protocol gets shell code, and the older PowerShell protocol adds a `:::` marker. A Fish check gives no output. | 0, or 1 for an unknown mode or a Fish check without candidates |
| Store maintenance | One fixed line, such as `control-plane-store-backup-succeeded` | 0 for success, 1 for a refusal |
| Store maintenance with `--help` | One usage line on standard output | 0 |
| Store maintenance with incorrect arguments | One usage line on standard error | 2 |
| Unexpected failure or failed output | One error log record on standard error, if the log level permits it | 70 |

`--log-level` accepts `DEBUG`, `INFO`, `WARNING`, `ERROR` and `CRITICAL`. The default is `WARNING`.
The maintenance commands have no machine-readable output option.

The SDL commands give these results:

| SDL command | Standard output | Exit code |
| --- | --- | --- |
| `sdl format` | Canonical SDL. `--write` prints the path. `--check` prints nothing. | 0, or 1 for a refusal or a source that is not canonical |
| `sdl resolve` | The lockfile path | 0, or 1 for a refusal |
| `sdl verify-imports` | `imports verified` | 0, or 1 for a refusal |
| `sdl publish` | A JSON publication record | 0, or 1 for a refusal |
| `semantic` commands | The result content, or the operation and its status. `--output json` prints one JSON result, also after a failure. | 0 success, 1 invalid, 2 usage, 3 unsupported, 4 operational, 70 internal |
| `processor manifest` | A JSON manifest | 0 |
| `processor plan`, `processor reconcile` | A JSON report. An invalid report is also printed. | 0, or 1 for an invalid report or a refusal |
| `processor satisfiability`, `processor exploit-path` | JSON evidence | 0, 1 for a refusal or an operational failure, or 2 for an unsupported result |
| `conformance processor`, `conformance backend` | A JSON or text report | 0, or 1 for a failed report. Unreadable backend fixtures also give 1. |

- Refusals and semantic diagnostics in human format go to standard error.
- Incorrect arguments print usage on standard error and return 2 for each SDL command.
- An unexpected failure returns 70 for each SDL command.
- Code 2 from an analysis command can mean incorrect use or an unsupported result. The JSON evidence shows the difference.

This review does not assess the internal behavior of the SDL commands.

## Guidance results

### Network guidance

| Area | Result and evidence | Disposition |
| --- | --- | --- |
| Resources and names: [AIP-121](https://google.aip.dev/121), [AIP-122](https://google.aip.dev/122) | Operations, participants, episodes and workflows have stable paths. Records use contract identifiers, not a `name` field. | Deliberate. Published contracts own the identifiers. |
| Standard methods: [AIP-131](https://google.aip.dev/131), [AIP-132](https://google.aip.dev/132), [AIP-133](https://google.aip.dev/133) | Reads use `GET`. Submission returns an operation receipt. No route lists operations. | No change. No accepted requirement asks for a list. |
| Custom methods: [AIP-136](https://google.aip.dev/136) | Actions use `POST` and a path segment, not `:verb`. | Deliberate. [rae#1797](https://github.com/OpenRAE/rae/issues/1797) keeps the paths. |
| Field names: [AIP-140](https://google.aip.dev/140) | HTTP models use lower snake case. Go names in private delivery references are not HTTP fields. | No change. |
| Operations: [AIP-151](https://google.aip.dev/151) | A receipt gives an operation identity. The status route gives its state and diagnostics. | Agrees in principle. The published operation model replaces `google.longrunning.Operation`. |
| Concurrency: [AIP-154](https://google.aip.dev/154) | Snapshot reads return a revision header. The store checks revisions in the commit. HTTP writes have no `etag`. Participant control uses an expected generation. | No change. |
| Idempotency: [AIP-155](https://google.aip.dev/155) | `Idempotency-Key` is optional for submission and required for resolution. Injects, controls, worker grants and runtime progress use other rules. See [replay and uncertain results](#replay-and-uncertain-results). | Agrees for keyed routes. Describe the header. See Finding 5. |
| Pagination: [AIP-158](https://google.aip.dev/158) | A snapshot is one state cut. The summary gives at most 10 recent rows. | No change. A new collection route needs pagination from its first version. |
| Compatibility: [AIP-180](https://google.aip.dev/180) | Exact API snapshots and recorded HTTP cases detect changes. | See the compatibility assessment. |
| Versions: [AIP-185](https://google.aip.dev/185) | Paths have no major version. Payloads have `schema_version`. | Deliberate at this time. An incompatible path or payload needs a version decision. |
| Errors: [AIP-193](https://google.aip.dev/193) | Bodies are fixed and contain no private cause. Some statuses and causes are wrong or unclear. | Findings 1, 3, 4, 5 and 6. |
| Retry: [AIP-194](https://google.aip.dev/194) | A full lane gives `503` and a retry time. A late `503` can follow an effect. The safe next step depends on the [replay identity](#replay-and-uncertain-results). | Findings 1 and 3. Finding 15 covers the documentation. |
| Authorization: [AIP-211](https://google.aip.dev/211) | Authentication, target and role checks occur before body validation and the domain call. The core then applies the [contract](#authorization-contracts) of the route family. | Agrees, with the deliberate differences below. |

### Go guidance

| Area | Result and evidence | Disposition |
| --- | --- | --- |
| [Package size](https://google.github.io/styleguide/go/best-practices#package-size) and cohesion | `control` exports 164 names. Its commands, plans, participants, runs and trials use one private owner. | No split now. Finding 14 removes one duplicate. [#42](https://github.com/OpenRAE/runtime/issues/42), [#44](https://github.com/OpenRAE/runtime/issues/44) and [#45](https://github.com/OpenRAE/runtime/issues/45) own internal structure. |
| [Interface ownership](https://google.github.io/styleguide/go/best-practices#interface-ownership-and-visibility) and size | Host ports belong to their consumer. `ControlPlane`, `AtomicStore` and `experiment.Host` are large, and the source records a reason for each. | Deliberate. Findings 9 and 10 correct documentation. |
| [Returned interfaces](https://google.github.io/styleguide/go/decisions#interfaces) | Constructors return sealed interfaces for admitted values. This prevents construction without validation. `NewMemory` returns `provider.AtomicStore`. `NewSQLite` and `NewPostgreSQL` return `DurableStore`. Other packages can implement both interfaces. | Deliberate. Admitted values use the encapsulation exception. The store interfaces are host ports. |
| Speculative abstractions | `execution.LocalAdapter` only embeds `Adapter`. The source records that the approved API keeps both names. | Deliberate. [rae#1825](https://github.com/OpenRAE/rae/issues/1825) names both types. |
| Invariants and validated types | Targets, records, decisions, plans and store capabilities have private fields or sealed interfaces. Constructors validate and copy their input. | Agrees with ADR-121 section 5. |
| [Contexts](https://google.github.io/styleguide/go/decisions#contexts) | Domain operations accept a context first. `control.New` does not. | Finding 7. |
| [Custom contexts](https://google.github.io/styleguide/go/decisions#custom-contexts) | `result.Context` contains validation facts. It does not replace `context.Context`. | No change. The name can confuse readers, but a new name breaks source code. |
| [Error structure](https://google.github.io/styleguide/go/best-practices#error-structure) | Six categories and stable codes support `errors.Is` and `errors.As`. External error text does not leave the runtime owner. | Agrees, except for Findings 1 and 13. |
| [In-band errors](https://google.github.io/styleguide/go/decisions#in-band-errors) | `InjectArtifact` returns a presence value. The other inject reads return a nil pointer when no record exists. | No change. The pointer results show absence, not an error. |
| [Panics](https://google.github.io/styleguide/go/best-practices#checks-and-panics) | `Commands` and `Target.Manifest` panic only after an internal invariant fails. The HTTP and command boundaries recover and return a fixed failure. | Deliberate. ADR-121 permits this use. |
| [Goroutine lifetimes](https://google.github.io/styleguide/go/decisions#goroutine-lifetimes) | HTTP and execution calls keep their capacity until the work ends. `Close` waits for a limited time and can be called again. | Agrees. A late call is documented. |
| [Cleanup](https://google.github.io/styleguide/go/best-practices#documentation-conventions-cleanup) | HTTP, runtime, store, lease, dispatcher and worker owners have explicit close or drain operations. | Agrees. Finding 2 covers the executable. |
| [Options](https://google.github.io/styleguide/go/best-practices#option-structure) | `control.Options` has 27 fields for independent services. `NewTarget` calls `NewTargetWithOptions` with empty options. | No general change. Finding 8 covers one field. |
| [Global state](https://google.github.io/styleguide/go/best-practices#globals) | Shared validators and descriptions are read-only. `store` keeps the lease of an uncertain restore until the process ends. The root command changes the global logger. | Finding 12. |
| Dependency direction | `httpapi` and `command` depend on domain packages. Domain packages do not import HTTP. `store` contains command-line code. | Finding 11. |
| Version metadata | `release.Version` owns the executable version. `httpapi.Options.Version` lets a host replace the described version. The conformance constructor accepts a report version. | No duplicate owner. No change. |
| [Test doubles](https://google.github.io/styleguide/go/best-practices#naming-doubles-helper-package) | `provider/providertest` exports the store test suite in a separate package. | Agrees with ADR-121 section 5. |

### Operation and transport checks

| Check | Result |
| --- | --- |
| Duplicate operations | HTTP routes call the domain operations. They contain no second operation engine. The command parameters are defined twice. See Finding 11. |
| Transport-specific domain services | `RecordAdmissionAudit` and `WorkerReference` support an adapter, but use the runtime owner's store and scope. [rae#1797](https://github.com/OpenRAE/rae/issues/1797) accepts them. |
| Authentication order | The body guard runs before authentication. Authentication runs before validation details. The guide records this order. |
| Information disclosure | Transport refusals have fixed bodies. Detailed reasons go only to the audit log. |
| Actor, target and run binding | Each route family has its own rule. See the [authorization contracts](#authorization-contracts). |
| Input bounds | Body size, JSON depth, identifiers, role bindings, lanes and budgets have limits. Finding 4 covers one inconsistent limit. |
| Cancellation | A client disconnect ends the wait. It does not stop an admitted effect. The guide records this rule. |
| State readback | Snapshot and summary values have one committed revision. Terminal status, snapshot and audit commit together. |

### Authorization contracts

The transport first checks the credential, the target and the role.
The core then applies one of these contracts:

| Operations | Core rule | Disposition |
| --- | --- | --- |
| Operation status, inject records and cancellation | The retained actor and all authorization scopes must be equal to those of the caller. The target and run must match. Cancellation also needs a control scope for the participant. | No change. Only the submitter reads the record. |
| Supervision controls, control responses and absence resolution | The caller must have the operator scope. The target and run must match. The caller must hold each participant-control scope of the operation. The original actor is not required. | Deliberate. An operator can supervise the work of another actor. |
| Absence evidence | The supervision rule applies. The actor and all authorization scopes of the cited control must also be equal to those of the caller. | No change |
| Worker invocation routes | The caller must have the backend scope and be the configured worker. The delivery reference, target and run must match. Routes with a binding also compare the complete binding. | Deliberate. A worker does not submit the operation, so the actor rule cannot apply. |
| Runtime progress | The caller must have the backend scope and be the worker in the reference. The store, run scope and complete reference must match the live sequence. | Deliberate. The work then uses the identity that started the sequence. |
| Participant views with governed access | The credential must have exactly one audience binding for the participant. No binding gives `403`. More than one gives `409`. | No change |
| Indeterminate operation resolution | The caller must have the operator scope. The target and run must match. The caller must hold each participant-control scope of the operation. The original actor is not required. | Deliberate. An operator can resolve the work of another actor. |
| Admission stop | The caller must have the operator scope. | No change |

The role column in the route inventory is therefore wider than the effective permission for some reads.
For example, an auditor passes the transport check for a control response. The core then refuses the request with `404`.
See [`owner.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/owner.go#L705), [`supervision.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/supervision.go#L65), [`worker_authority.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/worker_authority.go#L74), [`sequence.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/sequence.go#L134) and [`participant_routes.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/participant_routes.go#L142).

### Replay and uncertain results

A late `503` or a lost connection does not show whether the effect occurred.
The replay identity is different for each family:

| Family | Replay identity | After an uncertain result |
| --- | --- | --- |
| Plans, workflow cancellation, timeout reconciliation, participant commands, governed views and resolution | `Idempotency-Key`, bound to the actor, scopes, target, run, kind and request | Send the same request with the same key. |
| The same routes without a key, where the key is optional | None | Do not repeat the request automatically. Read the state first. |
| Inject trigger and inject delivery | `request_key` in the body. An `Idempotency-Key` header, if present, must be equal. | Send the same body again. |
| Supervision controls and cancellation dispatch | `control_id`, with the same actor, scopes and content | Send the same control again. The runtime uses the retained control and does not deliver it again. |
| Worker grants, observations and control claims | One use for each invocation or control | Do not expect a second grant. A repeat gets `409`. For an uncertain invocation, use the `indeterminate` route. |
| Worker responses | The response sequence and its content | Send the same response again. While the operation runs, different content with the same sequence gets `409`. After it stops, late acknowledgement, progress and outcome responses return the retained status. |
| Admission stop | The stopped state of the store | Send the request again. A second stop changes nothing. |
| Runtime progress | None. The sequence reference identifies the work, not one request. | Do not use a repeat to recover a lost result. It can start the next phase. Read the state first. |

See [`commitment.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/commitment.go#L184), [`supervision.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/supervision.go#L120), [`worker_authority.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/worker_authority.go#L136), [`worker_control.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/worker_control.go#L99), [`run_program.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/run_program.go#L149) and [`participant_routes.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/participant_routes.go#L348).

## Findings

### Finding 1: An expired runtime budget returns the wrong HTTP status

- **Class and priority**: Defect. High.
- **Affected API and evidence**: All routes that wait for the runtime. See [`local.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/execution/local.go#L96), [`value_free.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/value_free.go#L14), [`participant_routes.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/participant_routes.go#L59), `executionState` in the same file, [`supervision_routes.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/supervision_routes.go#L30) and [`routes.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/routes.go#L138).
- **Guidance**: [AIP-193](https://google.aip.dev/193) asks for one code for each kind of error. [AIP-194](https://google.aip.dev/194) recommends automatic retry for `UNAVAILABLE`, with limits on the request type. It does not recommend this for internal errors.
- **Observed behavior and impact**: `context.DeadlineExceeded` has no fault category. Four read routes in a probe returned `500`, and the resolution route returned `409`. From the source, the execution-state route returns `404` for the same error. The [Python call executor](https://github.com/OpenRAE/rae/blob/98e50ccc89f9aa38a9c9d2dbbc26adaa8e1f8429/implementations/python/packages/raes_runtime/control_plane_api/_offload.py) returns `503` for an expired budget. An operator sees an internal fault, a missing record or a conflict when the store is slow. The `500` path also records an `http-internal-error` audit event.
- **Smallest change**: Map an expired runtime budget to `503` with the reference text.
- **Owner**: `runtime/httpapi`, with the error classification in `runtime/control`
- **Consumers, compatibility and migration**: Source: none. Wire: the status changes to the reference status. Semantic: clients that treat `500`, `404` or `409` as final can now see `503`. No data migration.
- **Verification**: Use a store that does not return before the budget ends. Check a read, a supervision route, the execution-state route and the resolution route.
- **Overlap**: Filed as [#62](https://github.com/OpenRAE/runtime/issues/62). [rae#1797](https://github.com/OpenRAE/rae/issues/1797) requires the reference statuses to stay the same. [#58](https://github.com/OpenRAE/runtime/issues/58) permits no behavior change, so it does not cover this defect.

### Finding 2: The combined command does not receive cancellation

- **Class and priority**: Defect. Medium.
- **Affected API and evidence**: `raes`. See [`main.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/cmd/raes/main.go#L14) and [`sqlite_maintenance.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/store/sqlite_maintenance.go#L20).
- **Guidance**: [Contexts](https://google.github.io/styleguide/go/decisions#contexts) carry cancellation through the call chain. [Goroutine lifetimes](https://google.github.io/styleguide/go/decisions#goroutine-lifetimes) must be clear.
- **Observed behavior and impact**: The command passes `context.Background()` and does not use `os/signal`. A signal stops the process before deferred cleanup runs. Backup and restore can leave temporary files. This result comes from the source. No test sent a signal.
- **Smallest change**: Create the root context with `signal.NotifyContext`.
- **Owner**: `cmd/raes`
- **Consumers, compatibility and migration**: Source: none. Wire: not applicable. Semantic: an interrupted run can print a failure code and return an exit code, instead of ending from the signal. No data migration.
- **Verification**: Send a signal during a backup. Check the temporary files, the previous destination file and the exit code.
- **Overlap**: Filed as [#64](https://github.com/OpenRAE/runtime/issues/64). The [rae#1797](https://github.com/OpenRAE/rae/issues/1797) owner table gives cancellation to `cmd/raes`.

### Finding 3: A shutdown refusal reports a capacity error

- **Class and priority**: Defect. Medium.
- **Affected API and evidence**: All 43 routes. See [`handler.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/handler.go#L347) and `capacityError` in the same file.
- **Guidance**: [AIP-193](https://google.aip.dev/193) asks for an error that identifies its cause. [AIP-194](https://google.aip.dev/194) gives retry rules.
- **Observed behavior and impact**: After `Close` starts, a request gets `503`, `control-plane capacity unavailable` and `Retry-After: 1`. This handler does not open again. The reference gives `control-plane executor unavailable` and no `Retry-After` header. Clients can retry an instance that is stopping.
- **Smallest change**: Separate the closed state from a full lane.
- **Owner**: `runtime/httpapi`
- **Consumers, compatibility and migration**: Source: none. Wire: the text and one header change, but the status stays `503`. Semantic: clients no longer get a false retry time. No data migration.
- **Verification**: Check the response after `Close` and the response of a full lane.
- **Overlap**: Filed as [#63](https://github.com/OpenRAE/runtime/issues/63). [rae#1797](https://github.com/OpenRAE/rae/issues/1797) requires the reference statuses to stay the same.

### Finding 4: Some routes ignore a larger configured body limit

- **Class and priority**: Defect. Medium.
- **Affected API and evidence**: `httpapi.Security.MaxRequestBytes`. See [`security.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/security.go#L21), [`routes.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/routes.go#L111) and [`body.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/body.go#L33).
- **Guidance**: [AIP-193](https://google.aip.dev/193) asks for a useful error. [Documentation conventions](https://google.github.io/styleguide/go/best-practices#documentation-conventions) ask for clear parameter limits.
- **Observed behavior and impact**: The constructor accepts any positive limit. Plan and supervision bodies also have a fixed limit of 1,000,000 bytes. With a limit of 3,000,000 bytes, a valid plan of about 1,100,000 bytes got `409`. The host cannot use the configured limit, and the client gets no cause.
- **Smallest change**: Refuse a configured limit that the routes cannot apply, or apply the configured limit to these routes.
- **Owner**: `runtime/httpapi`
- **Consumers, compatibility and migration**: Source: none. Wire: the default limit does not change. Semantic: a refusal at construction can affect a host that sets a larger limit. That host must lower the value.
- **Verification**: Set a limit above 1,000,000 bytes. Check construction, or check a body on each side of the limit.
- **Overlap**: Filed as [#65](https://github.com/OpenRAE/runtime/issues/65).

### Finding 5: The OpenAPI description omits parts of the wire contract

- **Class and priority**: Design improvement. Medium.
- **Affected API and evidence**: `GET /openapi.json`. See [`openapi.json`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/openapi.json) and [`openapi.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/openapi.go).
- **Guidance**: [AIP-193](https://google.aip.dev/193) covers error bodies. [AIP-155](https://google.aip.dev/155) covers request identity. [AIP-127](https://google.aip.dev/127) covers the HTTP mapping.
- **Observed behavior and impact**: The description has no security scheme, no `Idempotency-Key` header and no `X-Raes-Snapshot-Revision` header. It gives no `401` response. `GET /health/ready` declares only `200`, but it can return `503`. The `422` schema shows a list, but the adapter returns one text value. The artifact route declares JSON, but it returns bytes. Generated clients cannot use these facts.
- **Smallest change**: Add the missing descriptions. Do not change route behavior.
- **Owner**: The owner of the published HTTP description, then `runtime/httpapi`
- **Consumers, compatibility and migration**: Source: none in Go. Wire: served requests do not change, but the published description does. Semantic: none for direct callers. Generated clients can change their error types and must be generated again.
- **Verification**: Compare the description with recorded responses for each route.
- **Overlap**: No open issue. The description is a capture of the Python reference. [rae#1797](https://github.com/OpenRAE/rae/issues/1797) keeps it, so the change needs a separate decision.

### Finding 6: Error bodies have no machine-readable reason

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: All error responses except readiness. `GET /health/ready` already returns a status and reasons. See `writeError` and `responseDetail` in [`handler.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/httpapi/handler.go#L478).
- **Guidance**: [AIP-193](https://google.aip.dev/193) asks for a stable reason and a stable message.
- **Observed behavior and impact**: The body has only `detail`. An idempotency conflict, a stale snapshot and a stopped admission all give `operation conflict`. A client must compare text and cannot select the correct recovery. The adapter keeps the cause private on purpose.
- **Smallest change**: Add one optional reason from a closed, value-free set. Keep `detail`.
- **Owner**: `runtime/httpapi` and the owner of the published HTTP description
- **Consumers, compatibility and migration**: Source: none. Wire: an added member can affect a client that refuses unknown members. Semantic: a new reason must not show that a hidden record exists. Existing clients need no migration if they ignore the member.
- **Verification**: Check that hidden and unknown operations give the same body. Check that no value from a request or backend occurs in the reason.
- **Overlap**: No open issue. This is additional behavior, so it is outside [#58](https://github.com/OpenRAE/runtime/issues/58).

### Finding 7: `control.New` does not accept a context

- **Class and priority**: Design improvement. Medium.
- **Affected API and evidence**: `control.New`. See [`run_context.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/run_context.go#L15) and [`owner.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/owner.go#L118).
- **Guidance**: [Contexts](https://google.github.io/styleguide/go/decisions#contexts): library code takes a context from its caller and does not create a base context.
- **Observed behavior and impact**: The constructor admits the store and recovers its ledger with `context.Background()`. Runtime budgets limit each call. A host cannot cancel startup. `ControlPlane.OpenRun` does the same type of work and accepts a context.
- **Smallest change**: Add a context parameter before the first release. After a release, add a second constructor.
- **Owner**: `runtime/control`
- **Consumers, compatibility and migration**: Source: a parameter breaks each call to `New`. Each caller must pass its context. Wire: none. Semantic: a canceled startup must keep the existing ownership and recovery rules.
- **Verification**: Cancel startup during store recovery. Check the lease, the target owner and a later start.
- **Overlap**: [rae#1825](https://github.com/OpenRAE/rae/issues/1825) fixes the approved API, so this needs its approval. Decide before [#60](https://github.com/OpenRAE/runtime/issues/60) publishes a release.

### Finding 8: `Options.InitialSnapshot` is always refused by `control.New`

- **Class and priority**: Design improvement. Medium.
- **Affected API and evidence**: `control.Options.InitialSnapshot`. See [`protocol.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/protocol.go#L433), [`owner.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/owner.go#L133) and [`modular_execution.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/conformance/modular_execution.go#L144).
- **Guidance**: [Option structure](https://google.github.io/styleguide/go/best-practices#option-structure) describes useful defaults. [Simplicity](https://google.github.io/styleguide/go/guide#simplicity) avoids unnecessary parts.
- **Observed behavior and impact**: `New` refuses each non-nil value with `runtime-composition-invalid`. The conformance runner is the only user. It removes the value before it calls `New`. The field has no comment that gives this rule.
- **Smallest change**: Move the value to the conformance input. As a smaller step, document that `New` refuses it.
- **Owner**: `runtime/conformance` and `runtime/control`
- **Consumers, compatibility and migration**: Source: removal breaks code that sets the field. That code must use the conformance input. Wire: none. Semantic: none, because `New` accepts no value now.
- **Verification**: Run the conformance cases that supply an initial snapshot. Update the exact API snapshots.
- **Overlap**: No open issue. Decide with Finding 7 before [#60](https://github.com/OpenRAE/runtime/issues/60).

### Finding 9: The accepted `ControlPlane` implementation is not documented

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: `control.ControlPlane` and the 12 functions that accept it. See [`protocol.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/protocol.go#L652) and [`owner_description.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/owner_description.go#L31).
- **Guidance**: [Designing effective interfaces](https://google.github.io/styleguide/go/best-practices#designing-effective-interfaces) asks for documented contracts and expected errors.
- **Observed behavior and impact**: Go code can implement the interface, because it has no unexported method. The functions accept only a value from this package. Most functions return `runtime-command-invalid` for other values. `SchedulingServiceFor` and `MixedRuntimeServiceFor` return `runtime-scheduling-unavailable`. `Readiness` returns an unready result. The type comment does not give this rule.
- **Smallest change**: State the rule and its errors on the type. Do not change the method set.
- **Owner**: `runtime/control`
- **Consumers, compatibility and migration**: Source, wire and semantic: none. No migration.
- **Verification**: Check the generated Go documentation. Existing tests cover the refusal.
- **Overlap**: [rae#1797](https://github.com/OpenRAE/rae/issues/1797) accepts the refusal and keeps the method set. [#42](https://github.com/OpenRAE/runtime/issues/42) covers the internal composition, not this comment.

### Finding 10: Two service interfaces have no documented access path

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: `control.TimeControl` and `control.ObservationReader`. See [`protocol.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/protocol.go#L116) and [`temporal.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/conformance/temporal.go#L159).
- **Guidance**: [Interface ownership](https://google.github.io/styleguide/go/best-practices#interface-ownership-and-visibility) asks for a reason to export an interface.
- **Observed behavior and impact**: No exported function returns either interface. A consumer must use a type assertion on `ControlPlane`. The conformance runner does this for time control. Scheduling, participant and mixed services have accessor functions.
- **Smallest change**: Document the assertion on each type. Add accessors only if a consumer needs them.
- **Owner**: `runtime/control`
- **Consumers, compatibility and migration**: Source: none for comments. Wire: none. Semantic: none. No migration.
- **Verification**: Check the generated Go documentation.
- **Overlap**: No open issue. [#42](https://github.com/OpenRAE/runtime/issues/42) changes the same owner.

### Finding 11: Store maintenance contains command-line code

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: `store.RunMaintenance`. See [`maintenance.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/store/maintenance.go#L22).
- **Guidance**: [Complex command-line interfaces](https://google.github.io/styleguide/go/best-practices#complex-clis) recommend that a library and its command-line code stay separate.
- **Observed behavior and impact**: The store package reads arguments, prints usage text and returns process exit codes. Go hosts cannot call check, backup or restore with typed inputs or get a classified error. The command tree defines the same parameters again.
- **Smallest change**: Export typed maintenance operations from `store`. Move argument and exit-code handling to `command`.
- **Owner**: `runtime/store` and `runtime/command`
- **Consumers, compatibility and migration**: Source: removal breaks callers of `RunMaintenance`. In this repository, only `command` and the parity runner call it. Wire: not applicable. Semantic: arguments, output and exit codes must stay the same.
- **Verification**: Run the existing command and maintenance tests without changes to their expected output.
- **Overlap**: [#43](https://github.com/OpenRAE/runtime/issues/43) covers the store code. The [rae#1797](https://github.com/OpenRAE/rae/issues/1797) preflight keeps parsing in leaf commands, so confirm this change first.

### Finding 12: The command package replaces the global logger

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: `command.Run`. See [`command.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/command/command.go#L35).
- **Guidance**: [Global state](https://google.github.io/styleguide/go/best-practices#globals): a library must not make its clients depend on global state.
- **Observed behavior and impact**: `Run` replaces the default `slog` logger for each call and restores it later. A process that imports this public package can lose or change log records during the call. ADR-121 section 6 also says that library code does not configure logging.
- **Smallest change**: Configure logging in `cmd/raes`.
- **Owner**: `cmd/raes` and `runtime/command`
- **Consumers, compatibility and migration**: Source: possibly one new parameter on `Run`. Wire: not applicable. Semantic: the executable must keep its log format and `--log-level` option.
- **Verification**: Check the log output of the executable at each level. Check that `Run` does not change `slog.Default`.
- **Overlap**: No open issue. The [rae#1797](https://github.com/OpenRAE/rae/issues/1797) owner table gives logging to `cmd/raes`.

### Finding 13: Profile errors have no fault category

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: `profile.NewStoreCapabilities`, `DeclarationFor`, `Select` and `RequireCapabilities`. See [`profile.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/profile/profile.go#L75).
- **Guidance**: [Error structure](https://google.github.io/styleguide/go/best-practices#error-structure): callers must not compare error text.
- **Observed behavior and impact**: These functions return plain errors, and `control.New` returns them unchanged. `fault.CategoryOf` finds no category. Only `ErrProfileUnavailable` can be tested with `errors.Is`. ADR-121 section 6 uses six fault categories.
- **Smallest change**: Return `fault` errors with stable codes. Keep the `ErrProfileUnavailable` identity.
- **Owner**: `runtime/profile`
- **Consumers, compatibility and migration**: Source: none. Wire: none, because HTTP construction uses an existing owner. Semantic: error text changes. A caller that compares text must change.
- **Verification**: Check the category and `errors.Is` for each refusal.
- **Overlap**: No open issue.

### Finding 14: Two packages define the same experiment shapes

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: `control.ExperimentProgress`, `AssignedTrial` and `TrialOutcomeVerifier`, and `experiment.Progress`, `AssignedTrial` and `OutcomeVerifier`. See [`assigned_trial.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/assigned_trial.go#L14), [`types.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/experiment/types.go#L95) and [`assigned_worker.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/experiment/assigned_worker.go#L17).
- **Guidance**: [Avoid unnecessary interfaces](https://google.github.io/styleguide/go/best-practices#avoid-unnecessary-interfaces) and [package size](https://google.github.io/styleguide/go/best-practices#package-size).
- **Observed behavior and impact**: The progress types have identical fields. The interfaces use different trial, result and identity types. Each `AssignedTrial` also has a private method of its own package. `control` converts between them. A new field needs changes in both packages.
- **Smallest change**: Use an alias for the identical progress type. Keep the interfaces that use admitted control types.
- **Owner**: `runtime/control` and `runtime/experiment`
- **Consumers, compatibility and migration**: Source: an alias keeps field access and composite literals. Code with a type switch on both names must change. Wire: none. Semantic: the two types become one. Reflection, type assertions, interface comparison and map keys can then give different results.
- **Verification**: Build the consumers and update the exact API snapshots.
- **Overlap**: [#42](https://github.com/OpenRAE/runtime/issues/42) and [#20](https://github.com/OpenRAE/runtime/issues/20) can change the same declarations. No open issue covers this duplicate.

### Finding 15: The HTTP reference page has no transport reference

- **Class and priority**: Design improvement. Low.
- **Affected API and evidence**: [`http.md`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/docs/public/api/http.md) and [`control-plane.md`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/docs/public/guides/control-plane.md).
- **Guidance**: [Documentation conventions](https://google.github.io/styleguide/go/best-practices#documentation-conventions) and [AIP-193](https://google.aip.dev/193).
- **Observed behavior and impact**: The guide sends readers to `http.md` for the constructor and transport contracts. That page has three general sentences. It gives no status, header, error or retry rules. It also does not say that a path identifier cannot contain `/`. The published `execution_scope_ref` schema permits this character, but the route cannot match it.
- **Smallest change**: Document the constructor, headers, statuses, error bodies, retry rules and path identifiers.
- **Owner**: `docs/public/api`
- **Consumers, compatibility and migration**: Source, wire and semantic: none. No migration.
- **Verification**: Compare the page with the route table and recorded responses.
- **Overlap**: No open issue. Do this after Findings 1, 3 and 4, so the page records the corrected behavior.

## Deliberate differences

Keep these behaviors. A Google convention alone is not a reason to change them.

- **Operation existence**: [AIP-211](https://google.aip.dev/211) prefers `403` for denied access. The runtime returns the same `404` for a hidden and an unknown operation. This prevents discovery of operation identities. See [`owner.go`](https://github.com/OpenRAE/runtime/blob/bdb0e10c0590532b0a3c27ba0c671d9b71d425ef/implementations/go/runtime/control/owner.go#L705).
- **Governed reads**: A governed participant `GET` commits its disclosure evidence before it returns the view. [AIP-131](https://google.aip.dev/131) describes a read of a resource. The evidence is an access record and is part of the release rule. These reads use effect capacity.
- **Read audit**: Snapshot and summary routes record the admitted request before the read. If the audit fails, no state leaves the runtime. The Python reference has the same order.
- **Body before authentication**: The adapter applies the size limit and reads the body first. [AIP-211](https://google.aip.dev/211) puts authorization before validation, and no validation detail leaves before authentication.
- **Resolution conflicts**: The resolution route returns `409` for an operational refusal. The reference source states this rule. The rule does not include an expired budget, which Finding 1 covers.
- **Command names and paths**: [rae#1797](https://github.com/OpenRAE/rae/issues/1797) keeps paths, statuses, payloads, commands and options.
- **One process**: The handler checks `WEB_CONCURRENCY` and `UVICORN_WORKERS`. The guide keeps this check to protect the single owner.
- **Fixed maintenance output**: Maintenance refusals give one value-free line. They do not show a path, scope or store cause.
- **Runtime-owned handles**: Functions refuse a `ControlPlane` from another implementation. This keeps authority with the admitted owner.

## Compatibility assessment

[AIP-180](https://google.aip.dev/180) separates these three types of compatibility.

### Source compatibility

- The module has no release. [#60](https://github.com/OpenRAE/runtime/issues/60) and [runtime#60](https://github.com/OpenRAE/runtime/issues/60) control publication.
- The approved API in [rae#1825](https://github.com/OpenRAE/rae/issues/1825) and the exact snapshots still apply before a release.
- Findings 7, 8 and 11 can break source code. Finding 12 can add a parameter, and Finding 14 can affect type switches.
- Findings 1 to 6, 9, 10, 13 and 15 need no source change by a Go consumer.
- A new method on an exported port also breaks each implementation. Use a separate optional interface for such an addition.

### Wire compatibility

- HTTP clients use the captured reference contract during the cutover.
- Findings 1 and 3 move responses to that contract. Finding 4 changes only a host with a larger limit.
- Finding 5 changes the published description, but not the served requests.
- Finding 6 adds a response member. Check strict clients before this change.
- No finding changes a path, a request model or a stored format.

### Semantic compatibility

- Finding 1 changes how a client classifies a slow store. The new `503` does not make each request safe to repeat. Use the rule for its [replay identity](#replay-and-uncertain-results).
- Finding 2 changes how an interrupted command ends.
- Finding 3 removes a false retry instruction.
- Finding 4 can refuse a host configuration that was accepted before.
- Finding 13 changes error text for invalid profiles.
- Finding 14 joins two type identities. This can change reflection, type assertions, interface comparison and map keys.
- All other findings must keep their current meaning.
- Hidden operations, governed reads, effect uncertainty and actor binding must not change in any remediation.

### Cutover constraints

- Keep the 43 routes, their authority and the recorded reference cases.
- Keep the published Python release active until [runtime#60](https://github.com/OpenRAE/runtime/issues/60) completes.
- Do not combine Findings 1, 3 or 4 with [#58](https://github.com/OpenRAE/runtime/issues/58), because that issue permits no behavior change.
- Use a separate approval for changes to the published HTTP description or the approved Go API.

## Exported Go names

This list comes from the non-test source files at the reviewed commit.

### `runtime/archive`

- Functions: `Open`
- Other types: `Archive`

### `runtime/command`

- Functions: `Commands`, `Run`

### `runtime/conformance`

- Functions: `MixedCaseIDs`, `ModularObligations`, `New`, `ProfileForManifest`
- Interfaces: `MixedHarness`, `ModularHarness`, `OpacityHarness`, `PolicyHarness`
- Other types: `ActionInput`, `ClockAdvance`, `ControlInput`, `MixedConfiguration`, `MixedControlConfiguration`, `MixedRequest`, `ModularCase`, `ModularSelection`, `ModularStep`, `OpacityCase`, `OpacityObservation`, `OpacityPoint`, `OpacityReadback`, `OpacityReadbackRequest`, `PolicyCase`, `ProjectionInput`, `Runner`, `Target`, `TargetOptions`, `TemporalRequest`

### `runtime/control`

- Functions: `AdmitTrialUnitRequest`, `DefaultSupervision`, `GovernedParticipantActionCommand`, `Liveness`, `MixedRuntimeServiceFor`, `New`, `NewInjectDeliveryBinding`, `NewMixedControlBinding`, `NewMixedRuntimeBinding`, `NewParticipantControlBinding`, `NewParticipantEpisodeBinding`, `NewSchedulingBinding`, `NewTarget`, `NewTargetWithOptions`, `OperationalSummary`, `OwnerInfo`, `ParticipantCommand`, `ParticipantServiceFor`, `PlanCommand`, `PlanDocumentCommand`, `Readiness`, `ReconcileWorkflowTimeouts`, `RecordAdmissionAudit`, `RecordParticipantControls`, `RecordWorkerObservation`, `SchedulingServiceFor`, `WorkerReference`, `WorkflowCancellationCommand`
- Interfaces: `AssignedTrial`, `AugmentationContentCompiler`, `Authority`, `Command`, `ControlPlane`, `ControlResolver`, `ControlResolverV2`, `CrossingActionTransformer`, `CrossingControlTransformer`, `CrossingResolver`, `CrossingViewTransformer`, `CutResolver`, `DeliveryCutResolver`, `FlowSinkResolver`, `Identity`, `InjectDeliveryBinding`, `InjectDeliveryResolver`, `InjectExecutionResolver`, `InvocationCutResolver`, `MaterializationArchivePublisher`, `MixedControlBinding`, `MixedRuntimeBinding`, `MixedRuntimeService`, `MixedTransitionEvaluator`, `ObservationProvider`, `ObservationReader`, `Pacer`, `ParticipantControlBinding`, `ParticipantDecisionResolver`, `ParticipantEpisodeBinding`, `ParticipantService`, `RegisteredPlan`, `RetryTrialRuntimeServices`, `RunContext`, `SchedulingBinding`, `SchedulingService`, `Target`, `TimeControl`, `TrialArchiveOwner`, `TrialObservation`, `TrialOutcomeVerifier`, `TrialRuntimeServices`
- Other types: `AdmissionAudit`, `ApparatusSummary`, `AssignedTrialRequest`, `Components`, `ControlInstallation`, `ControlResolution`, `ControlStageBinding`, `CrossingCut`, `CrossingEvidence`, `CrossingGates`, `CrossingIntent`, `CrossingResolution`, `CrossingTransformation`, `CrossingValidation`, `CrossingView`, `EffectKind`, `EffectOperation`, `EffectRealization`, `ExperimentProgress`, `ExperimentReplacement`, `ExperimentRequest`, `FlowSinkRequest`, `FlowSinkResolution`, `Health`, `InjectAdmission`, `InjectCaptureResult`, `InjectResolution`, `LiveCut`, `MixedBackendInstallation`, `MixedBackendService`, `MixedRuntimeInstallation`, `MixedRuntimeRequest`, `MixedServiceIdentity`, `MixedTransitionEvaluation`, `ObservationCapability`, `ObservationItem`, `ObservationRequest`, `ObservationSelector`, `Options`, `OwnerDescription`, `ParticipantAudienceBinding`, `ParticipantCancellationStatus`, `ParticipantCommandInput`, `ParticipantContextRequest`, `ParticipantContexts`, `ParticipantControlSubmission`, `ParticipantDecisionSelection`, `ParticipantEpisodeImplementation`, `ParticipantOutcomeRequest`, `ParticipantSelectionRequest`, `ParticipantTransition`, `ParticipantViewScope`, `PlanPhase`, `Request`, `ResolutionDisposition`, `ResolutionRequest`, `ResolvedInjectOutcome`, `RunProgress`, `SchedulingRequest`, `SequenceOptions`, `SummaryAudit`, `SummaryAuditEvent`, `SummaryOperation`, `SummaryOperations`, `SummaryResources`, `Supervision`, `SupervisionAction`, `SupervisionRequest`, `TargetOptions`, `TimeAction`, `TimeRequest`, `TrialCaptureObservation`, `TrialCleanupObservation`, `TrialConfigurationObservation`, `TrialExecutionObservation`, `TrialRetryObservation`, `TrialUnitRequest`, `TrialUnitResult`, `ViewEvidenceRequest`
- Constants: `AcceptCurrentSnapshot`, `AdvanceTime`, `Cancel`, `Evaluation`, `HandoffEffect`, `InjectEffect`, `InterruptEffect`, `JumpTime`, `Observe`, `Orchestration`, `PauseTime`, `Provisioning`, `Reconcile`, `ResetTime`, `ResumeTime`

### `runtime/execution`

- Functions: `NewLocal`
- Interfaces: `Adapter`, `Dispatcher`, `LocalAdapter`, `WorkerAuthority`
- Other types: `ControlDeliveryGrant`, `DeliveryBinding`, `EngineReference`, `InvocationGrant`, `Lane`, `Request`, `RuntimeSequenceReference`
- Constants: `Control`, `Deadline`, `Effect`, `Resolution`, `Store`

### `runtime/experiment`

- Functions: `BindAssigned`, `DecodeDecision`, `New`
- Interfaces: `Archive`, `AssignedTrial`, `AtomicJournal`, `Coordinator`, `Decision`, `EvidenceReader`, `Host`, `Journal`, `OutcomeVerifier`, `OwnerCaller`
- Other types: `Accounting`, `EvidenceInputs`, `Identity`, `Observation`, `Options`, `Phase`, `Progress`, `RecordBundle`, `RecordOptions`, `RecordSource`, `RunMetadata`, `Trial`

### `runtime/httpapi`

- Functions: `DefaultSecurity`, `New`
- Other types: `Handler`, `Options`, `Principal`, `Role`, `Security`, `SubjectBinding`
- Constants: `Auditor`, `Backend`, `Operator`

### `runtime/profile`

- Functions: `CoreCapabilities`, `DeclarationFor`, `NewStoreCapabilities`, `RequireCapabilities`, `Select`
- Other types: `ActorBoundary`, `Capability`, `Claim`, `Declaration`, `ID`, `RecoveryObservationRequirement`, `StoreCapabilities`
- Constants: `AuthenticatedHTTP`, `CoreActorContext`, `CoreMutationAuthority`, `CoreStartupReconciliation`, `Embedder`, `FutureUnspecified`, `HTTPAuthenticatedIdentity`, `HTTPBoundedAdmission`, `HTTPRevisionReads`, `HTTPSingleWorker`, `NotApplicable`, `OptionalIndeterminate`, `P0`, `P1`, `P2`, `P3`, `StoreAtomicClaims`, `StoreAtomicTerminal`, `StoreAudit`, `StoreDurable`, `StoreEphemeral`, `StoreOwnerLease`, `StoreRevisionCAS`, `StoreScopeBound`, `Unavailable`
- Variables: `ErrProfileUnavailable`

### `runtime/provider`

- Functions: `DecodeOperationRecord`, `DecodeRuntimeDecision`, `HistoryHead`, `IdempotencyClaimIdentity`, `NewOperationRecord`, `NewSequenceDecision`, `OperationData`, `RecordsEqual`, `RuntimeStoreDigest`, `ValidateIdempotencyReplay`, `ValidateIdenticalDecision`, `ValidateInvocationTransition`, `ValidateNewClaim`, `ValidateOperationTransition`
- Interfaces: `AtomicStore`, `LeaseProvider`, `OperationChangeReader`, `OperationRecord`, `OwnerBinding`, `OwnerLease`, `RuntimeDecision`, `Store`
- Other types: `AuditEvent`, `Capabilities`, `ClaimIdentity`, `ClaimOptions`, `ClaimState`, `InvocationState`, `LedgerIdentity`, `NewClaimBlock`, `ObservationMetadata`, `ObservationResult`, `OperationAdmissionContext`, `OperationChanges`, `OperationRecordData`, `RetainedInjectEvidence`, `RetainedObservation`, `SequenceDecision`, `SnapshotState`, `TerminalCommit`, `TerminalCommitMode`, `Transition`, `WorkflowState`
- Constants: `BlockCurrentState`, `BlockIndeterminate`, `BlockStaleBaseSnapshot`, `ClaimAllowed`, `OperationOnly`, `SnapshotBearing`
- Variables: `ErrAdmissionStopped`, `ErrConflict`, `ErrIdempotencyConflict`, `ErrIndeterminateBlocked`, `ErrStaleBaseSnapshot`

### `runtime/provider/providertest`

- Functions: `TestStore`

### `runtime/release`

- Functions: `Version`

### `runtime/result`

- Functions: `AdmitApplyResult`, `AdmitResult`, `AdmitStepResult`
- Interfaces: `EvidenceResolver`, `WorkflowStepEvidenceResolver`
- Other types: `Context`

### `runtime/store`

- Functions: `ClaimRuntimeDecisions`, `InitializePostgreSQL`, `NewMemory`, `NewPostgreSQL`, `NewSQLite`, `RunMaintenance`
- Interfaces: `DurableStore`
- Other types: `PostgreSQLConfig`

### `runtime/temporal`

- Functions: `DefaultConfiguration`, `Dial`, `New`, `NewRuntimeWorker`, `NewWorker`
- Interfaces: `Adapter`, `Client`, `Worker`
- Other types: `ClientOptions`, `Configuration`, `RuntimeWorkerOptions`, `WorkerOptions`
