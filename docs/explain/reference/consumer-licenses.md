# Consumer licences

This reference tells you which software you get from this repository and which terms apply.
You can use, import, link, change and distribute the software in proprietary applications.
You must keep the notices that the terms require.

## What you get

| Item | Contents | Terms |
| --- | --- | --- |
| Go module | Runtime source, test data and module notices | MIT for the runtime software |
| Source archive | The Go module directory, `LICENSE` and `THIRD_PARTY_NOTICES.md` | MIT for the runtime software |
| Linux AMD64 archive | The `raes` command, `LICENSE` and `THIRD_PARTY_NOTICES.md` | MIT for the runtime software, and the terms of each linked component |
| Go dependencies | Modules that Go downloads for a source build | The terms of each module |

The `LICENSE` file applies only to the runtime software.
It does not replace the terms of a dependency.
The notices in the Linux archive contain the terms of the Go library and each linked module.
The [module notices](../../../implementations/go/THIRD_PARTY_NOTICES.md) supply texts that some dependencies do not contain.
Keep these notices when you distribute the command or a program that contains the module.

The release has no plugin, wheel, installer, container image, virtual machine or offline bundle.
Publication stays disabled until [the coordinated launch](https://github.com/OpenRAE/rae/issues/1804).

## Permitted terms

The project accepts only the licences in the [Blue Oak list](https://blueoakcouncil.org/list), version 16.
The repository keeps an exact copy of the list and checks its SHA-256.
LGPL, GPL, AGPL and MPL terms are not in the list.
A dynamic link, a separate process, a container or a separate download gives no exemption for product software.

| Expression | Condition |
| --- | --- |
| One licence | It is in the list. |
| `AND` | Each licence is in the list. |
| `OR` | The record selects a permitted alternative. |
| `WITH` | The list does not contain this form. The check refuses it. |

## Data and documents

| Material | Terms |
| --- | --- |
| Documentation and test data in this repository | MIT |
| Blue Oak list | CC0-1.0 |
| JSON Schema files in a dependency | BSD-3-Clause, selected from two alternatives |
| Unicode data in the Go library and dependencies | Unicode-3.0 |

The repository has no fonts, media or guest images.
SDL documents and other data that you supply keep your terms.

## Software that you supply

The PostgreSQL store and the Temporal adapter connect to servers that you select.
The release does not contain these servers.
Read the terms of each server that you use.
The default store uses SQLite and needs no server.

## Known limit

The module `github.com/autonubil/go-wazuh` v1.4.0 is a dependency of the SDL module.
Its file `generator/spec.yaml` declares GPL 2.0 for the Wazuh API description.
The runtime compiles only the package `pkg/zlib` from this module.
No release file contains the declared file, and `go mod vendor` does not copy it.
Go downloads the complete module for a source build.
Do not distribute your Go module cache without a review of this file.

## Evidence

The file `build-inventory.json` identifies the source revision, archive digests and executable digest.
It contains each module version and checksum, grant, notice digest, review decision and result.
The two CycloneDX files give the grant of each component.
CI keeps unsigned and admitted files for seven days.

| Record | Location |
| --- | --- |
| Grant decisions | [license-grants.json](../../../implementations/tooling/release/license-grants.json) |
| Permitted licences | [blue-oak-v16.json](../../../implementations/tooling/release/blue-oak-v16.json) |
| Origins and authors | [THIRD_PARTY_NOTICES.md](../../../THIRD_PARTY_NOTICES.md) |
| Design | [Issue 17](../../decisions/issue-17-consumer-licenses.md) |

The records contain reviewed decisions. They do not prove authorship and they are not legal advice.

## Change an input

1. Find the actual terms of the exact version. Read nested notices and file headers.
2. If the terms are not permitted, use a different input.
3. Update the record in `license-grants.json`. Use the version and the checksum from `go.sum`.
4. Add a component for each part with different terms.
5. If the module does not contain a necessary notice, add it to the module notices.
6. Run `make licenses`.

A finding records a file that contains a copyleft term but that no supported build compiles.
The check refuses a finding for a compiled file.
Only a tool that the product lock does not contain can have an isolation record.
