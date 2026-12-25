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

# Install the locked Go in this checkout when PATH supplies another version.
install_go() {
  local lock=$1 version filename work
  version=$(jq -er .go.version "$lock") || return 1
  [[ "$(go env GOVERSION 2>/dev/null)" != "$version" && "$(uname -sm)" = 'Linux x86_64' ]] || return 0
  filename=$(jq -er .go.filename "$lock") || return 1
  mkdir -p .tools
  work=$(mktemp -d "$PWD/.tools/go-install.XXXXXXXX") || return 1
  if curl --fail --location --silent --show-error --output "$work/$filename" "https://dl.google.com/go/$filename" &&
    check_go_archive "$lock" "$work/$filename" && tar -C "$work" -xzf "$work/$filename"; then
    rm -rf -- .tools/go
    mv "$work/go" .tools/go
  fi
  rm -rf -- "$work"
  export PATH="$PWD/.tools/go/bin:$PATH"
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
  install_go "$lock"
  [[ "$(go env GOVERSION)" = "$(jq -er .go.version "$lock")" ]] || {
    echo 'Go version differs from the reviewed version.' >&2; return 1;
  }
  mkdir -p "$bin"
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
  elif [[ $# == "0" ]]; then
    build_checks
  else
    echo 'Use build-checks.sh [--verify-go-archive FILE].' >&2
    exit 2
  fi
fi
