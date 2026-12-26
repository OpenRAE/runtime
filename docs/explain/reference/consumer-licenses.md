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
LGPL, GPL, AGPL and MPL terms are not in the list.
A dynamic link, a separate process, a container or a separate download gives no exemption for product software.

## Data and documents

| Material | Terms |
| --- | --- |
| Documentation and test data in this repository | MIT |
| JSON Schema files in a dependency | BSD-3-Clause, selected from two alternatives |
| Unicode data in the Go library and dependencies | Unicode-3.0 |

The repository has no fonts, media or guest images.
SDL documents and other data that you supply keep your terms.

## Software that you supply

The PostgreSQL store and the Temporal adapter connect to servers that you select.
The release does not contain these servers.
Read the terms of each server that you use.
The default store uses SQLite and needs no server.

## Evidence

Each archive has a CycloneDX file. It identifies the archive digest, the modules and their licences.
The file `build-inventory.json` identifies the source revision and the digests of the archives and the executable.
CI keeps unsigned and admitted files for seven days.

The [permitted list](../../../implementations/tooling/release/grant.yaml) and the [design](../../decisions/issue-17-consumer-licenses.md) are in this repository.
The checks do not prove authorship and they are not legal advice.

## Change a dependency

1. Install the pinned tools with `bash tools/build-checks.sh --sbom-tools`.
2. Run `make licenses`.
3. If the check refuses a module, use a different module or a version with permitted terms.
4. If the module does not contain a necessary notice, add it to the module notices.
