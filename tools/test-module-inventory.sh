#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
setup() {
  rm -rf -- "$work/tree"
  mkdir -p "$work/tree/implementations/tooling/go" "$work/tree/implementations/go"
  git -C "$work/tree" init -q
  printf 'module example.org/product\n\ngo 1.27.5\n' > "$work/tree/implementations/go/go.mod"
  printf 'module example.org/tools\n\ngo 1.27.5\n' > "$work/tree/implementations/tooling/go/go.mod"
  printf '%s\n' '[{"dir":"implementations/go","path":"example.org/product"},{"dir":"implementations/tooling/go","path":"example.org/tools"}]' > "$work/targets.json"
  jq '{modules:.}' "$work/targets.json" > "$work/tree/implementations/architecture.json"
  git -C "$work/tree" add implementations
}
check() { bash "$root/tools/check-module-inventory.sh" "$work/tree" "$work/targets.json" "$work/osv.json"; }
refuse() { local reason=$1; if check > "$work/out" 2>&1; then echo "Expected inventory refusal: $reason" >&2; return 1; fi; }
test_both_modules() {
  setup
  cp "$work/targets.json" "$work/osv.json"
  check > "$work/out"
  diff -u <(jq -S 'sort_by(.dir)' "$work/targets.json") <(jq -S . "$work/out")
}
test_lost_module() {
  local change
  for change in nested missing duplicate unsafe mismatch osv verification link directory_link; do
    setup
    cp "$work/targets.json" "$work/osv.json"
    case "$change" in
      nested) mkdir "$work/tree/implementations/go/hidden"; cp "$work/tree/implementations/go/go.mod" "$work/tree/implementations/go/hidden/go.mod"; git -C "$work/tree" add . ;;
      missing) rm "$work/tree/implementations/tooling/go/go.mod" ;;
      duplicate) jq '.modules += [.modules[0]]' "$work/tree/implementations/architecture.json" > "$work/model"; cp "$work/model" "$work/tree/implementations/architecture.json" ;;
      unsafe) jq '.modules[0].dir="../outside"' "$work/tree/implementations/architecture.json" > "$work/model"; cp "$work/model" "$work/tree/implementations/architecture.json" ;;
      mismatch) printf 'module example.org/wrong\n' > "$work/tree/implementations/go/go.mod" ;;
      osv) printf '[]\n' > "$work/osv.json" ;;
      verification) printf '[]\n' > "$work/targets.json" ;;
      link) mv "$work/tree/implementations/go/go.mod" "$work/original"; ln -s "$work/original" "$work/tree/implementations/go/go.mod" ;;
      directory_link) mv "$work/tree/implementations/go" "$work/moved"; ln -s "$work/moved" "$work/tree/implementations/go" ;;
    esac
    refuse "$change"
  done
}
for case_name in "$@"; do "$case_name"; echo "PASS $case_name"; done
