#!/usr/bin/env bash
# CI evidence only. Mapping does not establish equivalence or proof admission.
set -euo pipefail
# Follow the tooling pin for source checks. The product fixtures can use a later revision.
crossing_revision=67d84de8d17366c0b25d124ef85662d6ccd7f2bf
crossing_version=v0.0.0-20261218230446-67d84de8d173
crossing_module=github.com/OpenRAE/rae/implementations/tooling/go
crossing_cache=.tools/inputs.git
crossing_digest() { local file=$1; sha256sum "$file" | cut -d ' ' -f1; }
check_crossing_report() {
    local report=$1
    jq -e '
      .version == 1 and (.cases | keys) == ["native-status-denied","native-status-unsupported"] and
      all(.cases[]; .events == [] and .carrier_issues == [] and
          .runtime_safety_issues == [] and .initial_issues == [])
    ' "$report" >/dev/null
}
# Replace the tool sources and formal specifications with the bytes at the tooling pin.
select_crossing_sources() {
    local root=$1
    if ! git -C "$crossing_cache" cat-file -e "$crossing_revision^{commit}" 2>/dev/null; then
        git -C "$crossing_cache" fetch --no-tags --depth=1 https://github.com/OpenRAE/rae.git "$crossing_revision" || return 1
    fi
    rm -rf -- "$root/implementations/tooling/go/cmd/crossingcheck" || return 1
    git -C "$crossing_cache" archive "$crossing_revision" -- implementations/tooling/go/{go.mod,go.sum,cmd/crossingcheck} \
        specs/formal/participant-semantics/{participant-crossing-models,information-flow-control,participant-crossing-multi-operation-models}.md |
        tar -xf - -C "$root"
}
check_crossing_sources() {
    local root=$1 output=$2 name expected actual
    local paths=(implementations/tooling/go/go.mod implementations/tooling/go/go.sum
        specs/formal/participant-semantics/{participant-crossing-models,information-flow-control,participant-crossing-multi-operation-models}.md)
    while IFS= read -r name; do
        [[ "$name" != *_test.go ]] && paths+=("$name")
    done < <(git -C "$crossing_cache" ls-tree -r --name-only "$crossing_revision" -- implementations/tooling/go/cmd/crossingcheck/ | sed -n '/\.go$/p')
    local pins='{}'
    for name in "${paths[@]}" \
        contracts/profiles/behavioral-relation/participant-crossing{,-multi-operation}-dpbb-finite-v1.json \
        contracts/concept-authority/history/behavioral-relations-v1-rev8.json; do
        [[ -f "$root/$name" && ! -L "$root/$name" ]] || return 1
        expected=$(git -C "$crossing_cache" show "$crossing_revision:$name" | sha256sum | cut -d ' ' -f1) || return 1
        actual=$(crossing_digest "$root/$name") || return 1
        [[ "$actual" = "$expected" ]] || return 1
        pins=$(jq -c --arg name "$name" --arg hash "sha256:$actual" '. + {($name):$hash}' <<<"$pins")
    done
    # sourcePins excludes the profiles and catalog; their bytes were checked above.
    jq 'with_entries(select(.key | startswith("contracts/") | not))' <<<"$pins" > "$output"
}
check_crossing_mapping() {
    local stage=$1 report=$2 sources=$3 models=$4 name expected
    check_crossing_report "$report" || return 1
    jq -e --slurpfile sources "$sources" --slurpfile models "$models/manifest.json" \
        --arg report "sha256:$(crossing_digest "$report")" \
        --arg model_manifest "sha256:$(crossing_digest "$models/manifest.json")" \
        --arg cases "sha256:$(crossing_digest "$stage/cases.json")" '
      .schema == "participant-crossing-runtime-mapping/v1" and
      .profile == "participant-crossing-dpbb-finite-v1@rev2" and
      .model == "api-423-run-319-crossing-kernel@rev2" and
      .projection == "participant-crossing-projection@rev1" and
      .taxonomy == "raes-behavioral-relations@rev8" and
      .source_digests == $sources[0] and
      .model_artifact_digests == ($models[0].artifact_digests + {"manifest.json":$model_manifest}) and
      .native_report_digest == $report and .artifact_digests == {"cases.json":$cases} and
      .case_count == 2 and .case_counts == {"incompatible":2} and
      .equivalence_result == "not-established" and .runtime_realization == "not-established" and
      .backend_conformance == "not-established" and (.limitations | length) == 4
    ' "$stage/manifest.json" >/dev/null || return 1
    while IFS=$'\t' read -r name expected; do
        [[ "$expected" = "sha256:$(crossing_digest "$models/$name")" ]] || return 1
    done < <(jq -r '.artifact_digests | to_entries[] | [.key,.value] | @tsv' "$models/manifest.json")
    jq -e '
      keys == ["native-status-denied","native-status-unsupported"] and
      all(.[]; .classification == "incompatible" and .runtime_safety_issues == [] and
          .events == [] and .visible_events == [] and
          .equivalence_result == "not-established" and .runtime_realization == "not-established" and
          .backend_conformance == "not-established")
    ' "$stage/cases.json" >/dev/null || return 1
    # Exact canonical case results at the reviewed tool pin. This preserves
    # gaps, incompatibilities, bindings, counters and the explicit non-claims.
    [[ "$(jq -cS . "$stage/cases.json" | sha256sum | cut -d ' ' -f1)" = \
        "575f3298d91448a34e1873db62266ddfda249a2d25419b3410e4df41bff2806b" ]]
}
run_crossing_evidence() (
    cd "$(dirname "${BASH_SOURCE[0]}")/.."
    export GOWORK=off GOENV=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0
    [[ "$(go env GOVERSION)" = "go1.27.5" ]]
    mkdir -p .tools
    local work
    work=$(mktemp -d "$PWD/.tools/crossing-evidence.XXXXXXXX")
    # Keep successful evidence. Discard any incomplete stage.
    trap 'rm -rf -- "$work"' EXIT
    mkdir "$work/bin" "$work/input" "$work/mapping" "$work/models"
    go mod download -json "$crossing_module@$crossing_version" > "$work/tool-module.json"
    jq -e --arg module "$crossing_module" --arg version "$crossing_version" '
      .Path == $module and .Version == $version and
      .Sum == "h1:us12+GdtRI7k8hrufrrUkdBYxOE4gKDC03wcoMimc1o=" and
      .GoModSum == "h1:1P4bpXQqI2/mCnFFmpnZBnoF2qNVM+SGvk2GIN/G3u0="
    ' "$work/tool-module.json" >/dev/null
    local module_dir locks
    module_dir=$(jq -er .Dir "$work/tool-module.json")
    locks=$(sha256sum "$module_dir/go.mod" "$module_dir/go.sum" implementations/go/go.mod implementations/go/go.sum)
    [[ "$(go -C "$module_dir" mod edit -json | jq '.Replace | length')" = "0" ]]
    [[ "$(go -C implementations/go mod edit -json | jq '.Replace | length')" = "0" ]]
    go -C "$module_dir" mod verify > "$work/tool-module-verify.txt"
    go -C "$module_dir" build -o "$work/bin/crossingcheck" ./cmd/crossingcheck
    go -C implementations/go build -o "$work/bin/crossingobserve" ./internal/runtime/crossingobserve
    [[ "$locks" = "$(sha256sum "$module_dir/go.mod" "$module_dir/go.sum" implementations/go/go.mod implementations/go/go.sum)" ]]
    printf '%s\n' "$locks" > "$work/module-locks.sha256"
    go version > "$work/compiler.txt"
    go version -m "$work/bin/crossingcheck" > "$work/tool-build.txt"
    go version -m "$work/bin/crossingobserve" > "$work/runtime-build.txt"
    git rev-parse HEAD > "$work/runtime-revision.txt"
    printf '%s\n' "$crossing_revision" > "$work/rae-revision.txt"
    sha256sum "$work/bin/"* > "$work/binaries.sha256"
    FIXTURES_DIR="$work/fixtures" bash tools/fixtures.sh
    select_crossing_sources "$work/fixtures"
    check_crossing_sources "$work/fixtures" "$work/source-digests.json"
    # No host files, network, credentials or surviving descendants in the observer.
    local -a sandbox=(bwrap --unshare-all --unshare-user --disable-userns --die-with-parent --new-session --cap-drop ALL
        --ro-bind "$work/bin/crossingobserve" /observer --proc /proc --dev /dev
        --tmpfs /tmp --chdir /tmp --clearenv --setenv HOME /tmp -- /observer)
    sha256sum --check --status "$work/binaries.sha256"
    timeout -k 5 60 "${sandbox[@]}" record > "$work/observations.json"
    sha256sum --check --status "$work/binaries.sha256"
    timeout -k 5 60 "${sandbox[@]}" < "$work/observations.json" > "$work/input/native-reports.json"
    check_crossing_report "$work/input/native-reports.json"
    sha256sum --check --status "$work/binaries.sha256"
    timeout -k 5 120 "$work/bin/crossingcheck" --repo-root "$work/fixtures" models --output-dir "$work/models" >/dev/null
    sha256sum --check --status "$work/binaries.sha256"
    timeout -k 5 120 "$work/bin/crossingcheck" --repo-root "$work/fixtures" mapping --input-dir "$work/input" --output-dir "$work/mapping" >/dev/null
    check_crossing_sources "$work/fixtures" "$work/source-digests.json"
    check_crossing_mapping "$work/mapping" "$work/input/native-reports.json" "$work/source-digests.json" "$work/models"
    (cd "$work" && sha256sum observations.json input/native-reports.json \
        models/manifest.json mapping/{cases,manifest}.json) > "$work/evidence.sha256"
    jq '{case_count,case_counts,equivalence_result,runtime_realization,limitations}' "$work/mapping/manifest.json"
    printf 'Crossing evidence: %s\n' "$work"
    trap - EXIT
)
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
    [[ "$#" = "0" ]] || exit 2
    run_crossing_evidence
fi
