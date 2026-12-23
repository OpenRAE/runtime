#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
fixture() {
  local item package name
  : > "$work/results.json"
  for item in store:TestPostgreSQLContract store:TestPostgreSQLOwnership control:TestTemporalLedgerDelivery control:TestTemporalSequenceDelivery control:TestTemporalOperationProcessLoss control:TestTemporalStopRecovery; do
    package="github.com/OpenRAE/runtime/implementations/go/runtime/${item%%:*}"
    name=${item#*:}
    for action in run pass; do
      jq -cn --arg package "$package" --arg name "$name" --arg action "$action" '{Package:$package,Test:$name,Action:$action}' >> "$work/results.json"
    done
  done
}
check() { bash "$root/tools/check-runtime-test-results.sh" "$work/results.json"; }
test_missing_service() {
  local change
  for change in missing skipped failed foreign no_run duplicate malformed package_failure skipped_child wrong_order; do
    fixture
    case "$change" in
      missing) sed -i '/TestTemporalOperationProcessLoss/d' "$work/results.json" ;;
      skipped) sed -i 's/"pass"/"skip"/g' "$work/results.json" ;;
      failed) sed -i 's/"pass"/"fail"/g' "$work/results.json" ;;
      foreign) sed -i 's|OpenRAE/runtime|foreign/runtime|g' "$work/results.json" ;;
      no_run) sed -i '/"run"/d' "$work/results.json" ;;
      duplicate) head -n 2 "$work/results.json" > "$work/extra"; cat "$work/extra" >> "$work/results.json" ;;
      malformed) echo '{' >> "$work/results.json" ;;
      skipped_child) echo '{"Package":"github.com/OpenRAE/runtime/implementations/go/runtime/store","Test":"TestPostgreSQLContract/live","Action":"skip"}' >> "$work/results.json" ;;
      wrong_order) tac "$work/results.json" > "$work/reversed"; cp "$work/reversed" "$work/results.json" ;;
      package_failure) echo '{"Package":"other","Action":"fail"}' >> "$work/results.json" ;;
    esac
    if check > "$work/output" 2>&1; then echo "Expected refusal: $change" >&2; return 1; fi
  done
}
test_live_fixtures() { fixture; check; }
if [[ $# == "0" ]]; then set -- test_missing_service test_live_fixtures; fi
for case_name in "$@"; do "$case_name"; echo "PASS $case_name"; done
