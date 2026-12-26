#!/usr/bin/env bash
# Build tools only after admission against independent, reviewed records.
set -euo pipefail

check_tool_module() {
  local lock=$1 key=$2 record=$3
  jq -e --slurpfile lock "$lock" --arg key "$key" '
    $lock[0].modules[$key] as $pin |
    (.Error == null) and (.Replace == null) and
    (.Path == $pin.path) and (.Version == $pin.version) and
    (.Sum == $pin.sum) and (.GoModSum == $pin.go_mod_sum) and
    (.Sum | type == "string" and startswith("h1:")) and
    (.GoModSum | type == "string" and startswith("h1:")) and
    (.Dir | type == "string" and startswith("/"))
  ' "$record" >/dev/null || { echo 'Tool module admission failed.' >&2; return 1; }
}

check_go_archive() {
  local lock=$1 archive=$2 size sum
  size=$(jq -er '.go.size | select(type == "number" and . > 0)' "$lock") || return 1
  sum=$(jq -er '.go.sha256 | select(test("^[0-9a-f]{64}$"))' "$lock") || return 1
  [[ -f "$archive" && ! -L "$archive" ]] &&
    [[ "$(stat -c %s -- "$archive")" = "$size" ]] &&
    [[ "$(sha256sum -- "$archive" | cut -d' ' -f1)" = "$sum" ]] || {
      echo 'Go archive admission failed.' >&2; return 1;
    }
}

# Install the pinned SBOM generator and licence checker.
install_sbom_tools() {
  local name version sum archive
  mkdir -p .tools/bin
  while read -r name version sum; do
    archive=".tools/$name.tar.gz"
    curl --proto "=https" --fail --silent --show-error --location --output "$archive" \
      "https://github.com/anchore/$name/releases/download/v$version/${name}_${version}_linux_amd64.tar.gz"
    sha256sum --check --strict <<<"$sum  $archive"
    tar -xzf "$archive" -C .tools/bin "$name"
  done <<'PINS'
syft 1.58.0 8bf6b1b9f1cd0b9eaca595f8f4b45f5d2815850a5b0f78d31fac0023772d24e8
grant 0.8.1 8e0818234b7cb37a17ff5a06a1582527c2582869a5fb831ef500dc7e5b318fc1
PINS
}

# Put a checked Go in this checkout when PATH does not have the reviewed version.
select_go() {
  local root=$1 lock=$2 version filename work
  version=$(jq -er .go.version "$lock") || return 1
  [[ "$(go env GOVERSION 2>/dev/null)" != "$version" ]] || return 0
  if [[ "$("$root/.tools/go/bin/go" env GOVERSION 2>/dev/null)" != "$version" ]]; then
    filename=$(jq -er .go.filename "$lock") || return 1
    work=$(mktemp -d "$root/.tools/go-install.XXXXXXXX") || return 1
    if curl --proto "=https" --fail --silent --show-error --location --output "$work/go.tar.gz" "https://dl.google.com/go/$filename" &&
      check_go_archive "$lock" "$work/go.tar.gz" &&
      tar -xzf "$work/go.tar.gz" -C "$work" &&
      { [[ ! -e "$root/.tools/go" ]] || mv "$root/.tools/go" "$work/previous"; } &&
      mv "$work/go" "$root/.tools/go"; then
      rm -rf -- "$work"
    else
      rm -rf -- "$work"
      return 1
    fi
  fi
  export PATH="$root/.tools/go/bin:$PATH"
}

locked_build() {
  local source=$1
  shift
  local before after
  # The source module owns its dependency locks. Do not select product locks.
  [[ -f "$source/go.sum" ]] || return 1
  before=$(sha256sum "$source/go.mod" "$source/go.sum") || return 1
  go mod edit -json "$source/go.mod" | jq -e '(.Replace // [] | length) == 0' >/dev/null || return 1
  go -C "$source" mod verify || return 1
  go -C "$source" build "$@" || return 1
  after=$(sha256sum "$source/go.mod" "$source/go.sum") || return 1
  [[ "$before" = "$after" ]] || { echo 'Tool locks changed.' >&2; return 1; }
}

build_checks() {
  local root=$PWD bin="$PWD/.tools/bin" lock="$PWD/implementations/tooling/release/toolchain-lock.json"
  local key record source_dir arch_dir rae_dir gitleaks_dir work
  export GOWORK=off GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly
  mkdir -p "$bin"
  select_go "$root" "$lock"
  [[ "$(go env GOVERSION)" = "$(jq -er .go.version "$lock")" ]] || {
    echo 'Go version differs from the reviewed version.' >&2; return 1;
  }
  # Admit every tool before building any tool.
  for key in arch rae gitleaks; do
    record="$root/.tools/$key-module.json"
    go mod download -json "$(jq -er --arg key "$key" '.modules[$key] | .path+"@"+.version' "$lock")" > "$record"
    check_tool_module "$lock" "$key" "$record"
  done
  arch_dir=$(jq -er .Dir .tools/arch-module.json)
  rae_dir=$(jq -er .Dir .tools/rae-module.json)
  gitleaks_dir=$(jq -er .Dir .tools/gitleaks-module.json)
  locked_build "$arch_dir" -o "$bin/" ./cmd/archcheck

  # Keep the existing SDK type check at the extracted runtime package path.
  work=$(mktemp -d "$root/.tools/checks.XXXXXXXX")
  trap 'rm -rf -- "$work"' EXIT
  cp -R "$rae_dir"/{go.mod,go.sum,cmd/raesvet,lint} "$work/"
  chmod -R u+w "$work"
  source_dir="$work/lint/getprefix/getprefix.go"
  grep -Fq 'github.com/OpenRAE/rae/implementations/go/runtime/temporal' "$source_dir"
  sed -i 's|github.com/OpenRAE/rae/implementations/go/runtime/temporal|github.com/OpenRAE/runtime/implementations/go/runtime/temporal|' "$source_dir"
  locked_build "$work" -o "$bin/raesvet" ./raesvet
  locked_build "$rae_dir" -o "$bin/" ./cmd/regressiontest github.com/golangci/golangci-lint/v2/cmd/golangci-lint
  locked_build "$gitleaks_dir" -o "$bin/gitleaks" .
  rm -rf -- "$work"
  trap - EXIT
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  if [[ ${1:-} == "--verify-go-archive" && $# == "2" ]]; then
    check_go_archive implementations/tooling/release/toolchain-lock.json "$2"
  elif [[ ${1:-} == "--sbom-tools" && $# == "1" ]]; then
    install_sbom_tools
  elif [[ $# == "0" ]]; then
    install_sbom_tools
    build_checks
  else
    echo 'Use build-checks.sh [--verify-go-archive FILE | --sbom-tools].' >&2
    exit 2
  fi
fi
