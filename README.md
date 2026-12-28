# Runtime

To get started and run a scenario, use [LilRÆ](https://github.com/openrae/lilrae).

This repository contains the Go reference runtime for OpenRÆ scenarios and backends.
It owns the control plane, HTTP adapter, execution, stores, workers and combined `raes` command.
[OpenRAE/rae](https://github.com/OpenRAE/rae) owns SDL, the processor, shared contracts, portable backends and `raes-mcp`.

## Build the command

Use Go 1.27.5.
Run these commands from the repository root.

```sh
export GOWORK=off GOENV=off GOTOOLCHAIN=local
go -C implementations/go build -mod=readonly -o ../../.tools/bin/raes ./cmd/raes
.tools/bin/raes --help
```

The module is `github.com/OpenRAE/runtime/implementations/go`.
See [the control plane guide](docs/public/guides/control-plane.md) and [the architecture reference](docs/architecture.md).
For local checks, see [Contribute](CONTRIBUTING.md).

The [extraction record](docs/extraction.md) identifies the source and test inputs.
The [release reference](docs/explain/reference/go-release.md) describes the six files and dry run.
Publication stays disabled until [the first runtime release](https://github.com/OpenRAE/runtime/issues/60).

## Licence

The runtime software has the [MIT licence](LICENSE).
Other software keeps its own terms.
See [the consumer licence reference](docs/explain/reference/consumer-licenses.md).
