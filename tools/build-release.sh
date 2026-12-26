#!/usr/bin/env bash
set -euo pipefail
repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
export PATH="$repo_root/.tools/bin:$PATH"
export GOWORK=off GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
# Build with the checked-in tooling locks. An empty CI cache is supported.
go -C "$repo_root/implementations/tooling/go" mod download
go -C "$repo_root/implementations/tooling/go" mod verify
go -C "$repo_root/implementations/tooling/go" build -trimpath -buildvcs=false -o "$stage/releaseevidence" ./cmd/releaseevidence
"$stage/releaseevidence" "$@"
