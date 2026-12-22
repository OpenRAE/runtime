#!/usr/bin/env bash
# Materialize test inputs only. The product never consults this directory.
set -euo pipefail
revision=94bda4061fb7e426c8e5786a5eea2106626ce449
cache=.tools/inputs.git
mkdir -p .tools
if [[ ! -d "$cache" ]]; then
    git init --bare -q "$cache"
fi
if ! git -C "$cache" cat-file -e "$revision^{commit}" 2>/dev/null; then
    git -C "$cache" fetch --no-tags --depth=1 https://github.com/OpenRAE/rae.git "$revision"
fi
[[ "$(git -C "$cache" rev-parse "$revision:contracts")" = "2b565777e0821ec578a6ab99d189688f0ba59ad4" ]]
inputs=(
    contracts/{fixtures,schemas,realization-envelopes}
    implementations/go/{contract/{admission,runtime},processor,processor/{realization,trial},internal/parity}/testdata
    docs/public/{_static/examples/first-scenario.sdl.yaml,guides/cli.md,sdl/validate-compile-plan.md,tutorials/first-scenario.md}
    examples/scenarios/guided-web-probe.sdl.yaml
    contracts/profiles/behavioral-relation/participant-crossing-dpbb-finite-v1.json
    contracts/profiles/behavioral-relation/participant-crossing-multi-operation-dpbb-finite-v1.json
    contracts/concept-authority/history/behavioral-relations-v1-rev8.json
    specs/formal/participant-semantics/{participant-crossing-models,information-flow-control,participant-crossing-multi-operation-models}.md
    implementations/tooling/go/{go.mod,go.sum}
)
while IFS= read -r name; do
    [[ "$name" != *_test.go ]] && inputs+=("$name")
done < <(git -C "$cache" ls-tree -r --name-only "$revision" -- implementations/tooling/go/cmd/crossingcheck/ | sed -n '/\.go$/p')
destination=${FIXTURES_DIR:-.tools/fixtures}
# A caller-supplied directory must be new. Never delete a caller's files.
if [[ "$destination" != ".tools/fixtures" && -e "$destination" ]]; then
    echo 'Fixture output already exists.' >&2
    exit 1
fi
work=$(mktemp -d .tools/fixtures.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
git -C "$cache" archive "$revision" -- "${inputs[@]}" | tar -xf - -C "$work"
# Compare every selected regular file with the exact pinned Git object.
expected=$(git -C "$cache" ls-tree -r --format='%(objectname)' "$revision" -- "${inputs[@]}")
actual=$(
    while IFS= read -r name; do
        [[ -f "$work/$name" && ! -L "$work/$name" ]] || exit 1
        printf '%s\n' "$work/$name"
    done < <(git -C "$cache" ls-tree -r --name-only "$revision" -- "${inputs[@]}") |
        git hash-object --no-filters --stdin-paths
)
[[ "$actual" = "$expected" ]]
if [[ "$destination" == ".tools/fixtures" ]]; then
    rm -rf -- .tools/fixtures
fi
mv "$work" "$destination"
