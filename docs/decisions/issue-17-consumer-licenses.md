# Consumer licenses

## Decision for issue 17

Status is accepted for issue 17.
Consumers must be able to use the product in proprietary software without LGPL or other copyleft obligations.
Established tools do the checks. The repository contains no license scanner of its own.

| Tool | Task |
| --- | --- |
| [Syft](https://github.com/anchore/syft) 1.58.0 | Find the modules and their licenses, and write the CycloneDX files |
| [Grant](https://github.com/anchore/grant) 0.8.1 | Refuse each license that is not in the permitted list |
| [ScanCode](https://github.com/aboutcode-org/scancode-toolkit) 33.0.0 | Find license notices and copyright holders in source files |

The tools have the Apache-2.0 license. The ScanCode data has the CC-BY-4.0 license. No tool is in a release file.
The scripts that install the tools check their SHA-256 digests.

### Configuration

The file [grant.yaml](../../implementations/tooling/release/grant.yaml) contains the [Blue Oak list](https://blueoakcouncil.org/list), version 16.
Grant refuses a license that is not in the list, and a module without a known license.
The only ignored package is the runtime module, which has the MIT license of this repository.

The file [syft.yaml](../../implementations/tooling/release/syft.yaml) selects the module files that Go downloaded.
Syft reads the license files in all folders of each module. Thus it also finds a nested license.

### Checks

| Location | Input |
| --- | --- |
| `make licenses`, in the CI job `supply-chain` | The modules in the product `go.mod` |
| The independent check of the release build | The CycloneDX files for the source and the released executable |
| `tools/check-source-licenses.sh`, after the independent check | The third-party source files that the runtime compiles, and the notices in the executable archive |
| `tools/check-consumer.sh`, after the independent check | A separate Go project that imports the source archive |

Syft reads the module list from the executable itself. Thus the inventory cannot differ from the released file.
The independent check makes both CycloneDX files again and compares the bytes.
For this reason, the release command omits the random identifier and the time that Syft adds.

The test `tools/test-licenses.sh` runs the pinned tools with the real configuration.
It confirms the refusal of direct, transitive and nested LGPL, an unknown license and a missing license.

ScanCode finds license notices in source files. Syft does not find these notices.
The check refuses each license that ScanCode does not classify as permissive or public domain.
It also refuses a release when a copyright holder in the compiled source is not in the delivered notices.
Before each scan, the script confirms that it refuses an LGPL notice.

The consumer check builds a small program and runs it without a network. The program writes a snapshot to a store.

### Limits

- The checks apply to the software that consumers receive. They do not apply to CI tools, because release files do not contain them.
- Grant accepts a module that has a permitted license and also a file with unknown terms.
- ScanCode reads the files that the runtime compiles. In other files of a module, only the license files are examined.
- No tool can find copied code that has no license notice and no copyright notice.
- ScanCode uses its own permissive class for source files. The Blue Oak list applies to the license of each module.

### Dependency decisions

The old driver used `modernc.org/libc`.
Its generated packages `sys/types` and `uuid/uuid` contain glibc files with LGPL notices, and `raes` compiled them.
The new driver is `github.com/ncruces/go-sqlite3` v0.39.0. It needs no CGO.
Its translated SQLite source has the public domain dedication of SQLite.

The runtime store keeps `database/sql`, the file format, the WAL mode and the owner lease.
The new driver creates sidecar files with the process umask.
The store creates these files with mode 0600 before it opens an existing ledger in WAL mode.
The driver has typed errors. The store uses them to classify corrupt files and busy ledgers.
A true result from the backup operation `Step` shows completion. The old driver gave the opposite value.

Temporal importers use Nexus annotations.
Version `v0.1.0` has no license file.
The selected revision `835bd8d49cb4` contains the MIT license.

The SDL module used a zlib port from `github.com/autonubil/go-wazuh`.
That module contains a file that declares GPL 2.0, and Go downloads the complete module.
OpenRAE/sdl#2186 replaced the port with the Go standard library.
The runtime selects SDL revision `1a39a27cbb1a`, which contains that change.

The release helpers come from the [tooling revision](https://github.com/OpenRAE/rae/tree/67d84de8d17366c0b25d124ef85662d6ccd7f2bf/implementations/tooling).
OpenRAE/rae had the MIT license from its first commit, before these helpers existed.
Two runtime documents incorrectly gave Apache-2.0. They now give MIT.
No license text or source file changed.

### Notices

The Go module contains [its own notices](../../implementations/go/THIRD_PARTY_NOTICES.md), because a link cannot supply necessary text.
The notices in the executable archive contain the root notices, the module notices, the Go terms and the notices of linked modules.
The release command collects the notices from all folders of each linked module.
