# Runtime architecture reference

The [repository boundary](decisions/issue-1891-runtime-repository-boundary.md) defines ownership.
The approved public repository is [OpenRAE/runtime](https://github.com/OpenRAE/runtime).
The [source design](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/explain/sdl/runtime-architecture.md) describes the execution lifecycle.
The [public API map](https://github.com/OpenRAE/rae/blob/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/docs/decisions/issue-1825-public-go-api.md) specifies the shared interfaces.
The [bootstrap manifest](source-manifest.json) identifies the original decisions and their source revision.
Resolve relative links in those decisions at that revision.

The [coordinated profile design](decisions/issue-15-coordinated-profile-design.md) proposes P3. P3 remains unavailable.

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
    Store -->|snapshots and operation records| Plane
    CLI -->|offline maintenance| Store
    Engine -->|workflow and activity records| Worker[Temporal worker]
    Engine -->|authorized invocation| Backend[Injected backend]
    Backend -->|results and evidence| Plane
    Plane -->|redacted response| HTTP
    Plane -->|authorized snapshot revision and data| HTTP
    HTTP -->|filtered snapshot and revision| Client
```

The HTTP adapter checks identity, request limits and access before execution.
The control plane enforces target and run scope.
Experiment evidence uses the backend manifest admitted for the run.
A supplied manifest must have the same content and backend contract.
SDL revision `94bda4061fb7e426c8e5786a5eea2106626ce449` adds evidence limits
and collection coverage to the shared public types.
SDL revision `1a39a27cbb1a4c23e4b1810fdeca27526915a325` adds a guest clock capability to these types.
The API snapshots include these shared declarations.
Store transactions and leases protect ownership during recovery.
The existing Temporal identities bind retries to the recorded execution.
Uncertain external effects still require resolution.
The HTTP, store, replay and lifecycle tests check these boundaries.
The split adds no credential, endpoint or execution capability.

### Snapshot reads

The control plane checks read access and loads one revision from the store.
The HTTP adapter keeps the episode history and results in the [snapshot response](public/api/http.md#snapshot-response).
It removes the contents of the closure records and the mixed composition fields from the response.
This prevents disclosure of the evidence references and the trial configuration in those fields.
The stored revision stays the same.

### Refused teardown

A teardown is a provisioning plan with delete operations.
The planner takes the realization envelope from the target manifest.
The provisioner can have a different configuration, and its interface does not supply that identity before dispatch.
Thus, the control plane can find a mismatch only in the result, after the backend effect.

The control plane permits an unchanged envelope or the envelope that the plan selects.
If a teardown result has a different envelope, the control plane refuses the result.
The operation becomes indeterminate, and its status names the envelope mismatch.

The backend can also delete resources when the control plane gets no result, or refuses the result for a different reason.
Thus, one rule applies to each dispatched teardown without an admitted result.
The control plane does not admit the content of the refused result.
It keeps each entry that the plan deletes, and sets the entry status to `indeterminate`.
The operation record and the snapshot change in one commit.
The rule also applies if the control plane refuses the inventory report of the teardown.

Each snapshot reader sees that the state of these resources is unknown, also after resolution or a restart.

Before the claim, the control plane makes sure that the store can record this snapshot.
If the store cannot, the control plane refuses the teardown and creates no operation.

The operation record keeps the addresses of the planned deletions from the claim, and no later change to the record can alter them.
If the process stops during a teardown, recovery applies the same rule with these addresses.
A record from an earlier runtime version does not have the addresses, so its entries keep their status.
Recovery accepts an applied teardown only if the observer reports each planned deletion and the snapshot no longer has the entry.
Otherwise, the operation becomes indeterminate and the rule applies.
Recovery does not change the status of other marked entries.

A provisioning entry keeps the `indeterminate` status until an admitted provisioning operation changes its resource.
An unchanged operation, an evaluation, an orchestration or a participant action does not establish the state of the resource.
Admission keeps the status, and each terminal commit makes sure that no `indeterminate` entry is lost without this authority.
The rule does not protect entries of other domains.
The control plane checks the envelope before it restores the status, so a new mismatch always has its own diagnostic.

A new effect stays blocked until an operator resolves the operation.
The refusal names the envelope mismatch only to a caller with the authority of the refused operation.
After resolution, a new teardown can delete the marked entries.
If the configurations still differ, the control plane refuses that teardown in the same way.
A reserved provider invocation keeps its reservation and requires proof of absence.

## Release boundary

The [consumer license design](decisions/issue-17-consumer-licenses.md) specifies the licence checks.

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
The active Release Please and publication workflows are in `.github/workflows/`.
Release Please calls runtime CI for the exact production commit and tag.
A separate job authorizes publication after verification and admission succeed.
[Issue 60](https://github.com/OpenRAE/runtime/issues/60) governs the first publication.
See the [release reference](explain/reference/go-release.md) for commands and evidence limits.

## Package dependencies

The model binds each package to its public declarations and permitted imports.
The migration tests read versioned reference inputs.
They supply no product code.
The extracted implementation remains unpublished until [the runtime release](https://github.com/OpenRAE/runtime/issues/60).

<!-- go-api implementations/go/internal/parity 19e720924f83880b45d8a7b088a32e72051c8a6347b1d2db748ec4990fbb023f -->
<!-- go-api implementations/go/runtime/experiment 4843babc2c2461bab84d03b6081d86f4f9becf5ff9649644fb728ead1507c451 -->
<!-- go-api implementations/go/runtime/profile 78c674a6abb180d35055d402e38beed3941caef26e521c76f52c3c7471b99e75 -->
<!-- go-api implementations/go/runtime/execution 35b293422eb24eae0a040aece46f21b3c4180e199bb53370a533765a14175bec -->
<!-- go-api implementations/go/runtime/provider b71caa89c814ab2b6424e5738cf461b80d36c997e8fa013e27b204be798ed83f -->
<!-- go-api implementations/go/runtime/result b7e7f29b2c99d80ab1f5bacac85ee07cdef86a356064836feaed488e22d7dde6 -->
<!-- go-api implementations/go/runtime/control dc06e190b85f57701d9dc2f9b14b8f631d12d3addc5ba1dffcd373b0c3d26016 -->
<!-- go-api implementations/go/runtime/store 12e78a0fa9c078b4ee24056fd8dcc7d781da077ad9dc44251a23f6eb565da5f1 -->
<!-- go-api implementations/go/runtime/provider/providertest 2aa48cda3452ad6997bfdbee8d64e66c4f8f9e6cee4254673abf7a842c798e62 -->
<!-- go-api implementations/go/internal/runtime/delivery 23cdf9f945a537d4823da3a59a7b5358118d9b5136f077f2f032cbd2bf8b622c -->
<!-- go-api implementations/go/runtime/temporal e085c34b8692b5d1590cd80e46c6f8a7098c0f5c7fb2909a78ad20e48f21e1ed -->
<!-- go-api implementations/go/runtime/conformance c7bcb3c6a0b5d191930e999bcea259e3d42643c00cc17e1a4faa4797aa8f2728 -->
<!-- go-api implementations/go/runtime/httpapi b431dc8f7796116678ca0d83ecc11773ff7fcb87665f51cdc4c85bf79678c517 -->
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
| `implementations/go/runtime/store` | runtime | true | true | implementations/go/runtime/profile, implementations/go/runtime/provider |
| `implementations/go/runtime/provider/providertest` | runtime | true | true | implementations/go/runtime/profile, implementations/go/runtime/provider |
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
| `docs/decisions/adrs/adr-122-go-architecture-model.md` | `04c2e499455425a12a51c41de94a72544681b744d280d14d156fdc39fbe6c033` |
| `docs/decisions/issue-1891-runtime-repository-boundary.md` | `24147ae3aa8329700000456d5347f9b5b52786cbd6f7ff8126bf27d07cca5667` |
<!-- go-component runtime e34ac9aa032e58e0470c83f2fd632806759b69afd7c1040dd73b43f332b33cf4 -->
<!-- go-component adapter 7a053ba4f589c5f3a370fd44acf7f9c68a9a3df60ec38df1468acf83b5c51ffa -->
<!-- go-component command ffea8811929783806c4a1167b0e4831281175a0a497bc4e11ad61cff2a6d755b -->
<!-- go-component parity 6177d4ce922889552750c76249a0b837a43bb592526379af4e8bb60af7f5589b -->
<!-- go-component tooling 41d391347aa50376cfadac4253ea58774bff2cb7f5f552ffd9e9015bd648dd02 -->

<!-- /go-view -->
