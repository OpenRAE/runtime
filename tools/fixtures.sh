#!/usr/bin/env bash
# Materialize test inputs only. The product never consults this directory.
set -euo pipefail
revision=67d84de8d17366c0b25d124ef85662d6ccd7f2bf
cache=.tools/inputs.git
mkdir -p .tools
if [[ ! -d "$cache" ]]; then
    git init --bare -q "$cache"
fi
if ! git -C "$cache" cat-file -e "$revision^{commit}" 2>/dev/null; then
    git -C "$cache" fetch --no-tags --depth=1 https://github.com/OpenRAE/rae.git "$revision"
fi
test "$(git -C "$cache" rev-parse "$revision:contracts")" = 7f8d53f24ab48bfe1801fee04cfb5908dc71d97a
inputs=(
    contracts/{fixtures,schemas,realization-envelopes}
    implementations/go/{contract/{admission,runtime},processor,processor/{realization,trial},internal/parity}/testdata
    docs/public/{_static/examples/first-scenario.sdl.yaml,guides/cli.md,sdl/validate-compile-plan.md,tutorials/first-scenario.md}
    examples/scenarios/guided-web-probe.sdl.yaml
)
work=$(mktemp -d .tools/fixtures.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
git -C "$cache" archive "$revision" -- "${inputs[@]}" | tar -xf - -C "$work"
rm -rf -- .tools/fixtures
mv "$work" .tools/fixtures
