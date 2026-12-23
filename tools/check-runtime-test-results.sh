#!/usr/bin/env bash
# Check the existing test run. A skipped case is not live-service evidence.
set -euo pipefail
[[ $# == "1" && -s $1 ]] || { echo 'A JSON test result file is required.' >&2; exit 2; }
jq -se '
  ["store:TestPostgreSQLContract", "store:TestPostgreSQLOwnership",
   "control:TestTemporalLedgerDelivery", "control:TestTemporalSequenceDelivery",
   "control:TestTemporalOperationProcessLoss", "control:TestTemporalStopRecovery"] as $required |
  . as $events |
  all($events[]; .Action != "fail") and
  all($required[]; split(":") as $case |
    [$events[] | select(.Package == ("github.com/OpenRAE/runtime/implementations/go/runtime/" + $case[0]) and .Test == $case[1])] as $matches |
    ([$matches[] | .Action | select(. == "run" or . == "pass")] == ["run", "pass"]) and
    all($events[] | select(.Package == ("github.com/OpenRAE/runtime/implementations/go/runtime/" + $case[0]) and
      (.Test // "" | . == $case[1] or startswith($case[1] + "/"))); .Action != "skip"))
' "$1" >/dev/null || { echo 'Required live runtime tests did not pass.' >&2; exit 1; }
