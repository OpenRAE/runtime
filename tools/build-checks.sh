#!/usr/bin/env bash
# Use the runtime architecture checker. Later RAE versions require an SDL module.
set -euo pipefail
bin="$PWD/.tools/bin"
mkdir -p "$bin"
tools=github.com/OpenRAE/rae/implementations/tooling/go
go mod download -json "$tools@v0.0.0-20261104214245-9b3146bf4d8a" > .tools/arch-module.json
go -C "$(jq -er .Dir .tools/arch-module.json)" build -o "$bin/" ./cmd/archcheck

# Keep the source analyzer's exact SDK type check at the new package path.
go mod download -json "$tools@v0.0.0-20261218230446-67d84de8d173" > .tools/rae-module.json
test "$(jq -er .Sum .tools/rae-module.json)" = 'h1:us12+GdtRI7k8hrufrrUkdBYxOE4gKDC03wcoMimc1o='
source_dir=$(jq -er .Dir .tools/rae-module.json)
work=$(mktemp -d .tools/checks.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
cp -R "$source_dir"/{go.mod,go.sum,cmd/raesvet,lint} "$work/"
chmod -R u+w "$work"
rule="$work/lint/getprefix/getprefix.go"
grep -Fq 'github.com/OpenRAE/rae/implementations/go/runtime/temporal' "$rule"
sed -i 's|github.com/OpenRAE/rae/implementations/go/runtime/temporal|github.com/OpenRAE/runtime/implementations/go/runtime/temporal|' "$rule"
go -C "$work" build -o "$bin/raesvet" ./raesvet
go -C "$source_dir" build -o "$bin/" ./cmd/regressiontest github.com/golangci/golangci-lint/v2/cmd/golangci-lint
GOBIN="$bin" go install github.com/zricethezav/gitleaks/v8@v8.30.1
