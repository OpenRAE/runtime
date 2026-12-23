# Consumer licenses

## Decision for issue 17

Status is accepted for issue 17.
The [release design](issue-14-runtime-verification-release-design.md) gives the admission rules.
The private Go command `releaseevidence` has one license check.
CI, the release build and the independent rebuild use the same check for product modules.
The six release files and the public Go interfaces stay the same.

The policy includes repository software and all software that consumers get or must use.
A separate download, dynamic link, process, service, container or virtual machine gives no exemption.
There is no product exception.
The [consumer reference](../explain/reference/consumer-licenses.md) gives the terms and the known limit.

### Decision data

The directory `implementations/tooling/release` contains the [Blue Oak list](https://blueoakcouncil.org/list.json) and the grant records.
The list version is 16. The check contains the SHA-256 of the exact list bytes.
All five ratings are permitted.
The policy identity includes both files.
The release build reads both files from the trusted checkout, not from the candidate source.

Each module record identifies the path, exact version and module checksum.
The checksum identifies all module bytes, thus a new version makes the old decision invalid.
A component record identifies a part of the module that has other terms or another origin.
The check rejects duplicate keys, unknown fields, and absent, obsolete or duplicate records.

The library `github.com/github/go-spdx/v2` parses [SPDX expressions](https://spdx.github.io/spdx-spec/v2.3.1/SPDX-license-expressions/).
Only the tooling module uses it.
A choice needs a selected alternative.
The check refuses `UNKNOWN`, `NONE`, `NOASSERTION`, private references, version ranges and all `WITH` expressions.
The list has no `WITH` expression.

### Module inspection

The check reads every file in each module of the product lock, and the source of the Go library.
It does not limit this step to compiled files, because Go downloads complete modules.

| Condition | Result |
| --- | --- |
| A file contains a copyleft term or native code | A finding with a reason is necessary. |
| A supported build compiles that file | No finding is possible. The check stops. |
| A nested notice has no component record | The check stops. |
| A component has no notice file | The module notices must contain the named section. |
| The runtime source contains a copyleft term, native code or nested notice | The check stops. |

The supported builds are Linux on AMD64 and ARM64, macOS on ARM64, and Windows on AMD64.
Only Linux on AMD64 has a released command.
The checks for the other platforms apply to source use.

The tooling lock uses the same check.
A tool module can have an isolation record. Such a module version must not be in the product lock.
The check also finds each action, image, release download and system package in the CI workflows.
Each one needs a tool record with its terms.
A tool without permitted terms needs an isolation record.
Each tracked file belongs to a material record.

### Notices and evidence

The Go module contains [its own notices](../../implementations/go/THIRD_PARTY_NOTICES.md), because a link cannot supply necessary text.
The notices in the executable archive contain the root notices, module notices, Go terms and all notices of linked modules.
The build extracts the archive and compares its members and notice bytes with the decisions.
The build also makes the module ZIP and requires its license and notices.

The CycloneDX files give a grant for each component.
The source document covers each complete module. The executable document covers the compiled parts.
The build inventory contains the decisions, notice digests, tool records, module checksum and results.
The independent rebuild must give identical files.

### Dependency decisions

The old driver used `modernc.org/libc`.
Its generated packages `sys/types` and `uuid/uuid` contain glibc files with LGPL notices, and `raes` compiled them.
The current upstream version has the same files.
The new driver is `github.com/ncruces/go-sqlite3` v0.39.0. It needs no CGO.
Its translated SQLite source has the public domain dedication of SQLite.
The new graph contains no file with a copyleft term that a supported build compiles.

The runtime store keeps `database/sql`, the file format, the WAL mode and the owner lease.
The new driver creates sidecar files with the process umask.
The store creates these files with mode 0600 before it opens an existing ledger in WAL mode.
The driver has typed errors. The store uses them to classify corrupt files and busy ledgers.
A true result from the backup operation `Step` shows completion. The old driver gave the opposite value.

Temporal importers use Nexus annotations.
Version `v0.1.0` has no license file.
The selected revision `835bd8d49cb4` contains the MIT license.

The SDL module imports the zlib port from `github.com/autonubil/go-wazuh` v1.4.0.
The port has no zlib notice. The module notices supply it.
The file `generator/spec.yaml` in that module declares GPL 2.0.
No supported build compiles it, and no release file contains it.
The runtime cannot remove this module, because the SDL module selects it.

The release helpers come from the [tooling revision](https://github.com/OpenRAE/rae/tree/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/implementations/tooling).
OpenRAE/rae had the MIT license from its first commit, before these helpers existed.
Two runtime documents incorrectly gave Apache-2.0. They now give MIT.
No license text or source file changed.

## Data flow and trust boundaries

```mermaid
flowchart LR
    Author[Maintainer] -->|reviewed grants and list digest| Policy
    subgraph Inputs outside the verifier
        Git[(Candidate Git objects)]
        Cache[(Module and tool files)]
        Stage[(Candidate archives and evidence)]
    end
    subgraph Trusted release command
        Policy[(Release policy)]
        Git -->|source and locks| Inspect[Inventory and build]
        Cache -->|packages and terms| Inspect
        Policy -->|exact decisions| Inspect
        Inspect -->|archives and expected digests| Compare[Compare files and results]
        Stage -->|six files| Compare
        Compare -->|complete evidence| Verify[Protected verifier]
    end
    subgraph Sandbox without network access
        Inspect -->|compiled consumer| Client[Go consumer]
        Client -->|local ledger| CLI[Installed raes]
        Inspect -->|extracted executable| CLI
        CLI -->|store result| Compare
        Client -->|snapshot result| Compare
    end
    Verify -->|signed subject identities and admission| Retained[(Retained evidence)]
    Retained -->|admitted bytes only| Publisher[Separate publisher]
```

The [Go model](../../implementations/architecture.json) keeps the runtime and tooling layers separate.
Only the runtime layer uses the driver packages.
The [runtime diagram](../architecture.md#execution-and-trust-boundaries) shows the same store and adapter interfaces.

The consumer is a separate Go project. It uses the module ZIP that the build makes from the source archive.
Go uses a new module cache and two local file sources. The build has no network source.
The consumer imports the public store and the Temporal adapter.
In the sandbox, it writes a snapshot, closes the ledger, opens it again and reads the revision.
The command from the executable archive then checks the same ledger.
A failure in one of these steps stops the build.
This check gives no assurance of an offline distribution.

## Protection and evidence

| Boundary and threat | Control | Evidence from the test |
| --- | --- | --- |
| Policy input changes a grant | Exact digest and strict syntax | A changed list or record stops the check. |
| A module conceals a second grant | Complete file scan and component records | A nested LGPL file or unknown notice stops the check. |
| A finding hides compiled source | Comparison with the compiled files | A finding for a compiled file stops the check. |
| A tool supplies product code | Separate locks and isolation records | An isolation record stops the product check. |
| An archive omits a notice | Comparison of extracted bytes | A changed notice file or extra member stops the build. |
| A process reads credentials | Empty sandbox environment and private storage | The consumer gets only its own ledger directory. |
| A store copy loses data | Lease, cancellation and atomic replacement | A cancelled copy fails. A new copy is complete. |
| A false success hides a broken command | Fixed output from installed files | A lost revision or refused ledger stops the build. |

The checker keeps the 4 MiB document limit.
An incomplete read stops the check.
The error gives a fixed code and the name of the reviewed input.

A digest cannot prove authorship or the effect of a license.
The decision depends on correct origin records and a trusted build system.
The search finds known license names. It cannot find copied source without a notice.
