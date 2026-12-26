#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
# A missing function must fail the test, not count as a refusal.
if ! grep -q "^check_tool_module()" "$root/tools/build-checks.sh"; then
  echo "Missing tool admission checks." >&2
  exit 1
fi
source "$root/tools/build-checks.sh"
declare -F check_tool_module >/dev/null
declare -F check_go_archive >/dev/null
mkdir -p "$root/.tools"
select_go "$root" "$root/implementations/tooling/release/toolchain-lock.json"
refuse() { if "$@" >"$work/out" 2>&1; then echo 'Expected refusal.' >&2; return 1; fi; }
test_tool_sum() {
  local lock="$root/implementations/tooling/release/toolchain-lock.json" field
  jq '.modules.rae | {Path:.path,Version:.version,Sum:.sum,GoModSum:.go_mod_sum,Dir:"/unused"}' "$lock" > "$work/module.json"
  check_tool_module "$lock" rae "$work/module.json"
  for field in Path Version Sum GoModSum; do
    jq --arg field "$field" '.[$field]="changed"' "$work/module.json" > "$work/bad.json"
    refuse check_tool_module "$lock" rae "$work/bad.json"
  done
  jq 'del(.GoModSum)' "$work/module.json" > "$work/bad.json"
  refuse check_tool_module "$lock" rae "$work/bad.json"
  # Change the real download record at the bootstrap boundary. No build may start.
  mkdir -p "$work/bin"
  export TOOL_REAL_GO
  TOOL_REAL_GO=$(command -v go)
  export TOOL_BUILD_SENTINEL="$work/build-started"
  cat > "$work/bin/go" <<'WRAPPER'
#!/usr/bin/env bash
set -euo pipefail
if [[ ${1:-} == "mod" && ${2:-} == "download" ]]; then
  "$TOOL_REAL_GO" "$@" | jq --arg field "$TOOL_BAD_FIELD" '.[$field]="changed"'
else
  for arg in "$@"; do
    if [[ $arg == "build" ]]; then
      touch "$TOOL_BUILD_SENTINEL"
      exit 97
    fi
  done
  exec "$TOOL_REAL_GO" "$@"
fi
WRAPPER
  chmod +x "$work/bin/go"
  for field in Path Version Sum GoModSum; do
    refuse env PATH="$work/bin:$PATH" TOOL_BAD_FIELD="$field" bash "$root/tools/build-checks.sh"
    [[ ! -e "$TOOL_BUILD_SENTINEL" ]] || { echo 'Build started before admission.' >&2; return 1; }
    grep -q 'Tool module admission failed.' "$work/out"
  done
  printf archive > "$work/go.tar.gz"
  jq --arg sum "$(sha256sum "$work/go.tar.gz" | cut -d' ' -f1)" '.go.size=7 | .go.sha256=$sum' "$lock" > "$work/lock.json"
  check_go_archive "$work/lock.json" "$work/go.tar.gz"
  jq '.go.size=8' "$work/lock.json" > "$work/bad-lock.json"
  refuse check_go_archive "$work/bad-lock.json" "$work/go.tar.gz"
  jq '.go.sha256=("0"*64)' "$work/lock.json" > "$work/bad-lock.json"
  refuse check_go_archive "$work/bad-lock.json" "$work/go.tar.gz"
}
test_go_selection() {
  # A different Go on PATH selects a checked copy in the checkout.
  local checkout="$work/checkout" lock="$work/go-lock.json" good="$work/good.tar.gz"
  mkdir -p "$checkout/.tools" "$work/archive/go/bin" "$work/old"
  printf '#!/bin/bash\necho go1.27.5\n' > "$work/archive/go/bin/go"
  printf '#!/bin/bash\necho go1.26.12\n' > "$work/old/go"
  cat > "$work/old/curl" <<'DOWNLOAD'
#!/bin/bash
echo download >> "$DOWNLOADS"
cp "$ARCHIVE" "${@: -2:1}"
DOWNLOAD
  chmod +x "$work/archive/go/bin/go" "$work/old/go" "$work/old/curl"
  tar -czf "$good" -C "$work/archive" go
  jq -n --arg sum "$(sha256sum "$good" | cut -d' ' -f1)" --argjson size "$(stat -c %s "$good")" \
    '{go:{version:"go1.27.5",filename:"go.tar.gz",size:$size,sha256:$sum}}' > "$lock"
  export DOWNLOADS="$work/downloads" ARCHIVE="$work/bad.tar.gz"
  printf changed > "$ARCHIVE"
  select_from_old() (
    PATH="$work/old:$PATH"
    select_go "$checkout" "$lock" && command -v go
  )
  refuse select_from_old
  grep -q 'Go archive admission failed.' "$work/out"
  [[ ! -e "$checkout/.tools/go" ]]
  ARCHIVE=$good
  [[ "$(select_from_old)" = "$checkout/.tools/go/bin/go" ]]
  # The next selection uses the installed copy without a download.
  [[ "$(select_from_old)" = "$checkout/.tools/go/bin/go" ]]
  [[ "$(wc -l < "$DOWNLOADS")" = "2" ]]
}
test_locked_build() {
  # A local replacement must stop before a tool can be built.
  mkdir -p "$work/source"
  printf 'module example.org/tool\n\ngo 1.27.5\nreplace example.org/foreign => ../foreign\n' > "$work/source/go.mod"
  : > "$work/source/go.sum"
  printf 'package main\nfunc main() {}\n' > "$work/source/main.go"
  refuse locked_build "$work/source" -buildvcs=false -o "$work/tool" .
  [[ ! -e "$work/tool" ]]
  sed -i '/^replace /d' "$work/source/go.mod"
  locked_build "$work/source" -buildvcs=false -o "$work/tool" .
  "$work/tool"
  # Run the real build path with the cached, independently reviewed modules.
  bash "$root/tools/build-checks.sh"
  for tool in archcheck raesvet regressiontest golangci-lint gitleaks; do
    [[ -x "$root/.tools/bin/$tool" ]]
  done
}
for case_name in "$@"; do "$case_name"; echo "PASS $case_name"; done
