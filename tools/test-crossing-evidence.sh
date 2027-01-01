#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
test_dir=$(mktemp -d .tools/crossing-test.XXXXXXXX)
trap 'rm -rf -- "$test_dir"' EXIT
# A missing implementation must fail before any build or fixture refresh.
source tools/check-crossing-evidence.sh
refuse() {
    if "$@" >"$test_dir/refusal.log" 2>&1; then
        echo 'Accepted changed crossing evidence.' >&2
        return 1
    fi
}
test_native_cuts() {
    cat > "$test_dir/report.json" <<'JSON'
{"version":1,"cases":{"native-status-denied":{"events":[],"carrier_issues":[],"runtime_safety_issues":[],"initial_issues":[]},"native-status-unsupported":{"events":[],"carrier_issues":[],"runtime_safety_issues":[],"initial_issues":[]}}}
JSON
    check_crossing_report "$test_dir/report.json"
    for change in '.cases.extra = .cases["native-status-denied"]' '.cases["native-status-denied"].events = [{"label":"crossing.delivery"}]' '.cases["native-status-unsupported"].runtime_safety_issues = ["preservation"]' '.cases["native-status-denied"].carrier_issues = ["identity-context-mismatch"]' 'del(.cases["native-status-denied"])'; do
        jq "$change" "$test_dir/report.json" > "$test_dir/bad.json"
        refuse check_crossing_report "$test_dir/bad.json"
    done
    echo 'PASS test_native_cuts: exact cases; changed events and integrity findings refused'
}
test_mapping() {
    # The fixture selection uses its own destination. It cannot replace CI inputs.
    FIXTURES_DIR="$test_dir/fixtures" bash tools/fixtures.sh
    [[ -f "$test_dir/fixtures/contracts/profiles/behavioral-relation/participant-crossing-dpbb-finite-v1.json" ]]
    # The product fixtures use a later revision with different text in this specification.
    refuse check_crossing_sources "$test_dir/fixtures" "$test_dir/changed.json"
    select_crossing_sources "$test_dir/fixtures"
    check_crossing_sources "$test_dir/fixtures" "$test_dir/source-digests.json"
    printf '\n' >> "$test_dir/fixtures/specs/formal/participant-semantics/information-flow-control.md"
    refuse check_crossing_sources "$test_dir/fixtures" "$test_dir/changed.json"
    mkdir "$test_dir/mapping" "$test_dir/models"
    local name model_digests='{}'
    for name in abstract.aut abstract.json concrete.aut concrete.json; do
        printf '{}\n' > "$test_dir/models/$name"
        model_digests=$(jq -c --arg name "$name" --arg hash "sha256:$(crossing_digest "$test_dir/models/$name")" '. + {($name):$hash}' <<<"$model_digests")
    done
    jq -n --argjson digests "$model_digests" '{artifact_digests:$digests}' > "$test_dir/models/manifest.json"
    test_native_cuts
    cat > "$test_dir/mapping/cases.json" <<'JSON'
{"native-status-denied":{"backend_calls":0,"backend_conformance":"not-established","classification":"incompatible","configuration":{"apparatus":"native-local-stub","final_sink":false,"profile":"P0"},"crossing_rows_added":2,"cut":"p0","entry_point":"ParticipantService.ReadStatus","equivalence_result":"not-established","events":[],"final_sink_enforced":false,"input_class":"forbidden","issues":["incomplete-observation","unmodeled-error"],"observation_gaps":["incomplete-observation"],"observed_error":"native-crossing-refusal","operation_outcomes":["failed"],"operation_records_added":1,"runtime_binding":{"audience":"audience:one","controller":"runtime.control-plane.participant-retrieval","episode":"episode:one","participant":"participants.agent","policy_cuts":["cut:old","cut:new"],"principal":"operator","run_scope":"run:default","target":"stub"},"runtime_realization":"not-established","runtime_safety_issues":[],"snapshot_revisions":[1,2],"states":[{"capability":"unresolved","cut":"p0","decision":"none","delivery":"none","gate":"unresolved","head":"h0","intent":null,"last":null,"phase":"idle"}],"unexercised":["enabled-choice-completeness","production-backend","independent-reproduction"],"visible_events":[]},"native-status-unsupported":{"backend_calls":0,"backend_conformance":"not-established","classification":"incompatible","configuration":{"apparatus":"native-local-stub","final_sink":false,"profile":"P0"},"crossing_rows_added":2,"cut":"p0","entry_point":"ParticipantService.ReadStatus","equivalence_result":"not-established","events":[],"final_sink_enforced":false,"input_class":"unsupported","issues":["incomplete-observation","unmodeled-error"],"observation_gaps":["incomplete-observation"],"observed_error":"native-crossing-refusal","operation_outcomes":["failed"],"operation_records_added":1,"runtime_binding":{"audience":"audience:one","controller":"runtime.control-plane.participant-retrieval","episode":"episode:one","participant":"participants.agent","policy_cuts":["cut:old","cut:new"],"principal":"operator","run_scope":"run:default","target":"stub"},"runtime_realization":"not-established","runtime_safety_issues":[],"snapshot_revisions":[1,2],"states":[{"capability":"unresolved","cut":"p0","decision":"none","delivery":"none","gate":"unresolved","head":"h0","intent":null,"last":null,"phase":"idle"}],"unexercised":["enabled-choice-completeness","production-backend","independent-reproduction"],"visible_events":[]}}
JSON
    # mappingBundle hashes all retained model files, including the manifest.
    jq -n --slurpfile sources "$test_dir/source-digests.json" --slurpfile models "$test_dir/models/manifest.json" --arg manifest "sha256:$(crossing_digest "$test_dir/models/manifest.json")" --arg report "sha256:$(crossing_digest "$test_dir/report.json")" --arg cases "sha256:$(crossing_digest "$test_dir/mapping/cases.json")" '{schema:"participant-crossing-runtime-mapping/v1",profile:"participant-crossing-dpbb-finite-v1@rev2",model:"api-423-run-319-crossing-kernel@rev2",projection:"participant-crossing-projection@rev1",taxonomy:"raes-behavioral-relations@rev8",source_digests:$sources[0],model_artifact_digests:($models[0].artifact_digests + {"manifest.json":$manifest}),native_report_digest:$report,artifact_digests:{"cases.json":$cases},case_count:2,case_counts:{incompatible:2},equivalence_result:"not-established",runtime_realization:"not-established",backend_conformance:"not-established",limitations:["a","b","c","d"]}' > "$test_dir/good-manifest.json"
    cp "$test_dir/mapping/cases.json" "$test_dir/good-cases.json"
    cp "$test_dir/good-manifest.json" "$test_dir/mapping/manifest.json"
    check_crossing_mapping "$test_dir/mapping" "$test_dir/report.json" "$test_dir/source-digests.json" "$test_dir/models"
    for change in '.case_count=3' '.case_counts={match:2}' '.native_report_digest="sha256:bad"' '.source_digests={}' '.model_artifact_digests={}' 'del(.model_artifact_digests["manifest.json"])' '.model_artifact_digests["manifest.json"]="sha256:bad"' '.model_artifact_digests["extra.json"]="sha256:bad"' '.artifact_digests={}' '.equivalence_result="established"'; do
        jq "$change" "$test_dir/good-manifest.json" > "$test_dir/mapping/manifest.json"
        refuse check_crossing_mapping "$test_dir/mapping" "$test_dir/report.json" "$test_dir/source-digests.json" "$test_dir/models"
    done
    cp "$test_dir/good-manifest.json" "$test_dir/mapping/manifest.json"
    for name in concrete.json manifest.json; do
        cp "$test_dir/models/$name" "$test_dir/saved-model"
        printf '\n' >> "$test_dir/models/$name"
        refuse check_crossing_mapping "$test_dir/mapping" "$test_dir/report.json" "$test_dir/source-digests.json" "$test_dir/models"
        mv "$test_dir/saved-model" "$test_dir/models/$name"
    done
    # Rehash the changed cases: a consistent hash must not hide a changed result.
    jq '.["native-status-denied"].issues=[]' "$test_dir/good-cases.json" > "$test_dir/mapping/cases.json"
    jq --arg hash "sha256:$(crossing_digest "$test_dir/mapping/cases.json")" '.artifact_digests["cases.json"]=$hash' "$test_dir/good-manifest.json" > "$test_dir/mapping/manifest.json"
    refuse check_crossing_mapping "$test_dir/mapping" "$test_dir/report.json" "$test_dir/source-digests.json" "$test_dir/models"
    echo 'PASS test_mapping: source, model, manifest, report, case hashes, counts and reviewed results checked'
}
for name in "$@"; do
    case "$name" in test_mapping|test_native_cuts) "$name" ;; *) exit 2 ;; esac
done
