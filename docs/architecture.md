# Runtime architecture reference

The [repository boundary](decisions/issue-1891-runtime-repository-boundary.md) defines ownership.
The approved public repository is [OpenRAE/runtime](https://github.com/OpenRAE/runtime).
The [source design](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/explain/sdl/runtime-architecture.md) describes the execution lifecycle.
The [public API map](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/issue-1825-public-go-api.md) specifies the shared interfaces.
The [bootstrap manifest](source-manifest.json) identifies the original decisions and their source revision.
Resolve relative links in those decisions at that revision.

## Emergency stop

The [stop design](decisions/issue-6-emergency-stop.md) shows the execution tree and its trust boundaries.
The [Go API](public/api/runtime.md) separates the receipt from evidence of cessation.

## Execution and trust boundaries

`github.com/OpenRAE/runtime/implementations/go` owns the combined `raes` command.
It imports `command/authoring` from the pinned RAE module.
RAE owns `raes-mcp`, the language, processor, contracts, portable backends and canonical fixtures.
Only the runtime module imports the live adapters.

```mermaid
flowchart LR
    Client[HTTP caller] -->|bounded request and credentials| HTTP
    User[Local operator] -->|arguments and input| CLI
    subgraph Runtime process
        HTTP[runtime/httpapi] -->|principal and admitted request| Plane[runtime/control]
        CLI[runtime/command] -->|authoring commands| SDL[RAE public APIs]
        Plane -->|admission and compilation| SDL
        Plane -->|scoped operations| Engine[Local or Temporal adapter]
    end
    Plane -->|claims, audit and snapshots| Store[(Provider store)]
    CLI -->|offline maintenance| Store
    Engine -->|workflow and activity records| Worker[Temporal worker]
    Engine -->|authorized invocation| Backend[Injected backend]
    Backend -->|results and evidence| Plane
    Plane -->|redacted response| HTTP
```

The HTTP adapter checks identity, request limits and access before execution.
The control plane enforces target and run scope.
Experiment evidence uses the backend manifest admitted for the run.
A supplied manifest must have the same content and backend contract.
SDL revision `94bda4061fb7e426c8e5786a5eea2106626ce449` adds evidence limits
and collection coverage to the shared public types.
The API snapshots include these shared declarations.
Store transactions and leases protect ownership during recovery.
The existing Temporal identities bind retries to the recorded execution.
Uncertain external effects still require resolution.
The HTTP, store, replay and lifecycle tests check these boundaries.
The split adds no credential, endpoint or execution capability.

## Release boundary

The [release design](decisions/issue-14-runtime-verification-release-design.md) defines the verification and release controls.
The organization secret `SONAR_TOKEN` is shared with this repository, as with SDL.
Only `sonar-scan` reads it after runtime checks.
Analysis runs for same-repository pull requests, except Dependabot, and pushes to `dev` and `main`.
Fork pull requests and manual runs receive no Sonar secret.
The required `sonar` job checks the scan result on every event.
Verification, release builds and admission require that job to pass.
Title and body guards run separately. Only pull request CI runs can cancel earlier runs.
The private tooling command builds archives and checks evidence in separate jobs.
It reads the product module as data.
Neither module imports the other.
The `predicate` operation checks inputs without candidate execution and binds both repositories' inputs.
Only a protected verifier can admit the six attested files.
The verifier rebuilds and checks the candidate before it writes a new admission record.
The embedded `publisher.sh` uses separate authorization and retained bytes without a rebuild.
One shared check compares the complete remote asset names, recorded IDs and bytes
before tag creation, immediately before publication and after publication.
Prepared admission, publication and Release Please workflows remain outside `.github/workflows/`.
All prepared jobs have a false condition.
The active workflows end at unsigned checking or protected admission.
Publication stays disabled until OpenRAE/rae#1804.
See the [release reference](explain/reference/go-release.md) for commands and evidence limits.

## Package dependencies

The model binds each package to its public declarations and permitted imports.
The migration tests read versioned reference inputs.
They supply no product code.
The extracted implementation remains unpublished until [the common launch](https://github.com/OpenRAE/rae/issues/1804).

<!-- go-api implementations/go/internal/parity 19e720924f83880b45d8a7b088a32e72051c8a6347b1d2db748ec4990fbb023f -->
<!-- go-api implementations/go/runtime/experiment e52f3f4a3250d232fcab34cb16c6324b0329ccc36868312c7a3818b557a73ec1 -->
<!-- go-api implementations/go/runtime/profile 78c674a6abb180d35055d402e38beed3941caef26e521c76f52c3c7471b99e75 -->
<!-- go-api implementations/go/runtime/execution 1df158c319b4287976f97593b4522438ef760db5c41cb2278a25f1cdd577743a -->
<!-- go-api implementations/go/runtime/provider d3965cceb617d0ab38ff06838cc1362496b5ff5085ef2519bab766e63d82b2e9 -->
<!-- go-api implementations/go/runtime/result 4b5ab08ad0bbe60c10c8145ff6400cfad06083af7305875102c98e02761d749b -->
<!-- go-api implementations/go/runtime/control dfcc78c6882ee1d587ffbdff40fec5ce8783948a481f6668a600d6f6fe5a3324 -->
<!-- go-api implementations/go/runtime/store 12e78a0fa9c078b4ee24056fd8dcc7d781da077ad9dc44251a23f6eb565da5f1 -->
<!-- go-api implementations/go/runtime/provider/providertest 2aa48cda3452ad6997bfdbee8d64e66c4f8f9e6cee4254673abf7a842c798e62 -->
<!-- go-api implementations/go/internal/runtime/delivery 23cdf9f945a537d4823da3a59a7b5358118d9b5136f077f2f032cbd2bf8b622c -->
<!-- go-api implementations/go/runtime/temporal 05b12b7435b6320d15048c4cbb439043a16d1c93ea5f00387c7df51a2321395e -->
<!-- go-api implementations/go/runtime/conformance ea7d15799e23eaeb41bd3f68bf7a9a5febe63cfccf02c9a6ddafea6e5fe08b00 -->
<!-- go-api implementations/go/runtime/httpapi 913f6ea3ca245557205cbc115778c5f1a8690e71b2437f2e6b349fc4b68984a0 -->
<!-- go-api implementations/go/runtime/archive 388b6b8edceb8fc35db2d0187d99f3e3624a1ce0ded37a105ced93664b8b9387 -->
<!-- go-api implementations/go/runtime/command 81484eb661506211d84ee1c9b2e6857f194b37234e0b7bc54099a060701538d1 -->
<!-- go-api implementations/go/runtime/release d12cc4cae18475164a4ed8b30c9a5362186adf107958fbd083e16fd6405f9595 -->
<!-- go-api implementations/go/cmd/raes dd92019f9ac35814436893305a3163d7a7ce002936e9c6037a734e820cc1c2fa -->
<!-- go-api implementations/go/internal/runtime/crossingobserve dd92019f9ac35814436893305a3163d7a7ce002936e9c6037a734e820cc1c2fa -->
<!-- go-api implementations/tooling/go/cmd/releaseevidence dd92019f9ac35814436893305a3163d7a7ce002936e9c6037a734e820cc1c2fa -->
<!-- go-view -->

| Layer | Status | Allowed dependencies |
| --- | --- | --- |
| `runtime` | implemented packages |  |
| `adapter` | implemented packages | runtime |
| `command` | implemented packages | adapter |
| `parity` | implemented packages | runtime, adapter |
| `tooling` | implemented packages |  |

```mermaid
flowchart BT
    L0["runtime"]
    L1["adapter"]
    L1 --> L0
    L2["command"]
    L2 --> L1
    L3["parity"]
    L3 --> L0
    L3 --> L1
    L4["tooling"]
```

| Package owner | Layer | Cross-layer visibility | Consumer importable | Actual dependencies |
| --- | --- | --- | --- | --- |
| `implementations/go/internal/parity` | parity | false | false | implementations/go/runtime/command, implementations/go/runtime/control, implementations/go/runtime/httpapi, implementations/go/runtime/provider, implementations/go/runtime/store |
| `implementations/go/runtime/experiment` | runtime | true | true |  |
| `implementations/go/runtime/profile` | runtime | true | true |  |
| `implementations/go/runtime/execution` | runtime | true | true |  |
| `implementations/go/runtime/provider` | runtime | true | true | implementations/go/runtime/execution, implementations/go/runtime/experiment, implementations/go/internal/runtime/delivery, implementations/go/runtime/profile |
| `implementations/go/runtime/result` | runtime | true | true |  |
| `implementations/go/runtime/control` | runtime | true | true | implementations/go/internal/runtime/delivery, implementations/go/runtime/execution, implementations/go/runtime/experiment, implementations/go/runtime/profile, implementations/go/runtime/provider, implementations/go/runtime/result, implementations/go/runtime/store |
| `implementations/go/runtime/store` | runtime | true | true | implementations/go/runtime/execution, implementations/go/runtime/profile, implementations/go/runtime/provider |
| `implementations/go/runtime/provider/providertest` | runtime | true | true | implementations/go/runtime/execution, implementations/go/runtime/profile, implementations/go/runtime/provider |
| `implementations/go/internal/runtime/delivery` | runtime | false | false | implementations/go/runtime/execution |
| `implementations/go/runtime/temporal` | runtime | true | true | implementations/go/internal/runtime/delivery, implementations/go/runtime/execution |
| `implementations/go/runtime/conformance` | runtime | true | true | implementations/go/runtime/archive, implementations/go/runtime/control, implementations/go/runtime/provider, implementations/go/runtime/store |
| `implementations/go/runtime/httpapi` | adapter | true | true | implementations/go/runtime/control, implementations/go/runtime/execution, implementations/go/runtime/profile, implementations/go/runtime/release |
| `implementations/go/runtime/archive` | runtime | true | true |  |
| `implementations/go/runtime/command` | adapter | true | true | implementations/go/runtime/store |
| `implementations/go/runtime/release` | adapter | true | true |  |
| `implementations/go/cmd/raes` | command | false | false | implementations/go/runtime/command, implementations/go/runtime/release |
| `implementations/go/internal/runtime/crossingobserve` | runtime | false | false | implementations/go/runtime/control, implementations/go/runtime/provider, implementations/go/runtime/store, implementations/go/runtime/profile |
| `implementations/tooling/go/cmd/releaseevidence` | tooling | false | false |  |

| Trust-view evidence | SHA-256 |
| --- | --- |
| `docs/decisions/adrs/adr-121-go-engineering-standards.md` | `49217f20d43a33c553797580f6cbc16fb4784e4f0ad207507c7f5dafafcaaae1` |
| `docs/decisions/adrs/adr-122-go-architecture-model.md` | `bb34edd9eb80bb56645ef57f4f48eb3113ac02e95b7af696f32de3bdb8d11fa6` |
| `docs/decisions/issue-1891-runtime-repository-boundary.md` | `e8233ecdf836dbbad4dda9ef373572dd466f1cf59ad0eeb4ab01cc9fd476e406` |
| `docs/decisions/issue-6-emergency-stop.md` | `64138dd8beed37ceb2fab92cc2e1b609e1d20c01bd3d30b57f16e87a7f7d7a2e` |
<!-- go-component runtime ec5b0218aa6068380321ac07068c66e060cadd852fcf2b34ab8cd22453907542 -->
<!-- go-component adapter 9597619eb0f9b6ce2819e8afa36c1b637391d9f8c99c6a133e857254a078833d -->
<!-- go-component command c2bc9f3b61986d2d1189f4a7af78d8ea0a58a512bad31aa352efc95c64fe607c -->
<!-- go-component parity 0a6e36052c6f3ef2e4ce180f14e783d28afaf8e55e5919ed1d322e90ba939240 -->
<!-- go-component tooling 2e6b2d014cef5fd62e858059824ea87d46b2e56f5d025efec324c7303aa6eede -->

<!-- /go-view -->
