#!/usr/bin/env bash
# Run the pinned tools and the real configuration on small Go modules.
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
release="$root/implementations/tooling/release"
lgpl=/usr/share/common-licenses/LGPL-2.1

# check NAME COMMENT: make a consumer of the module that is in the cache, then check its licences.
check() {
  mkdir -p "$work/$1/consumer"
  printf 'module example.org/consumer\n\ngo 1.27.5\n\nrequire example.org/dep v1.0.0%s\n' "$2" > "$work/$1/consumer/go.mod"
  SYFT_GOLANG_LOCAL_MOD_CACHE_DIR="$work/$1/cache" "$root/.tools/bin/syft" scan "dir:$work/$1/consumer" \
    --config "$release/syft.yaml" --quiet --output "cyclonedx-json=$work/$1/sbom.cdx.json"
  jq -e '.components[] | select(.name == "example.org/dep")' "$work/$1/sbom.cdx.json" >/dev/null
  "$root/.tools/bin/grant" check --config "$release/grant.yaml" "$work/$1/sbom.cdx.json"
}
dependency() {
  local directory="$work/$1/cache/example.org/dep@v1.0.0"
  mkdir -p "$directory/nested"
  echo "$directory"
}
refuse() {
  if check "$@" > "$work/out" 2>&1; then echo "Expected refusal: $1" >&2; return 1; fi
  grep -q 'example.org/dep' "$work/out"
}

test_permitted_licence() {
  cp "$root/LICENSE" "$(dependency permitted)/LICENSE"
  check permitted ''
}
test_direct_lgpl() {
  cp "$lgpl" "$(dependency direct)/LICENSE"
  refuse direct ''
}
test_transitive_lgpl() {
  cp "$lgpl" "$(dependency transitive)/LICENSE"
  refuse transitive ' // indirect'
}
test_nested_lgpl() {
  local directory
  directory=$(dependency nested)
  cp "$root/LICENSE" "$directory/LICENSE"
  cp "$lgpl" "$directory/nested/LICENSE"
  refuse nested ''
}
test_unknown_licence() {
  echo 'Ask the author before you use this software.' > "$(dependency unknown)/LICENSE"
  refuse unknown ''
}
test_missing_licence() {
  dependency missing >/dev/null
  refuse missing ''
}
for case_name in "$@"; do "$case_name"; echo "PASS $case_name"; done
