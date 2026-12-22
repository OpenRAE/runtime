# Adapted from OpenRAE/rae implementations/tooling/release/go-publish.yml.
set -euo pipefail
shopt -s inherit_errexit
[[ "${EXPECTED_SHA}" =~ ^[0-9a-f]{40}$ ]]
[[ "${EXPECTED_TAG}" =~ ^implementations/go/v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
[[ "${EXPECTED_RELEASE_ID}" =~ ^[1-9][0-9]*$ ]]
[[ "${GITHUB_REPOSITORY}" = "OpenRAE/runtime" ]]
[[ "${EXPECTED_DRAFT}" = "true" || "${EXPECTED_DRAFT}" = "false" ]]
version="${EXPECTED_TAG#implementations/go/v}"
expected_names="$(printf '%s\n' "runtime-${version}-source.tar.gz" "raes-${version}-linux-amd64.tar.gz" 'build-inventory.json' 'release-evidence-index.json' "runtime-${version}-source.tar.gz.cdx.json" "raes-${version}-linux-amd64.tar.gz.cdx.json" | LC_ALL=C sort)"
jq -e 'type == "array" and length == 6 and all(.[]; (keys | sort) == ["filename","sha256","size"] and (.filename | type) == "string" and (.sha256 | test("^[0-9a-f]{64}$")) and (.size | type) == "number" and .size >= 0 and .size <= 536870912 and .size == (.size | floor)) and ([.[].filename] | unique | length) == 6' <<<"${ADMITTED_ASSETS}" >/dev/null
[[ "$(jq -r '.[].filename' <<<"${ADMITTED_ASSETS}" | LC_ALL=C sort)" = "${expected_names}" ]]
actual_names="$(find dist evidence -mindepth 1 -maxdepth 1 -printf '%y %f\n' | LC_ALL=C sort)"
[[ "${actual_names}" = "$(sed 's/^/f /' <<<"${expected_names}")" ]]
verify_local() {
  local name="$1" size="$2" digest="$3" file
  case "${name}" in
    *.json) file="evidence/${name}" ;;
    *) file="dist/${name}" ;;
  esac
  [[ -f "${file}" && ! -L "${file}" ]]
  [[ "$(stat -c '%s' "${file}")" = "${size}" ]]
  printf '%s  %s\n' "${digest}" "${file}" | sha256sum --check --strict --quiet
}
while IFS=$'\t' read -r name size digest; do
  verify_local "${name}" "${size}" "${digest}"
done < <(jq -r '.[] | [.filename,.size,.sha256] | @tsv' <<<"${ADMITTED_ASSETS}")
resolve_tag() {
  local ref type sha object depth=0
  ref="$(gh api --method GET --paginate --slurp "repos/${GITHUB_REPOSITORY}/git/matching-refs/tags/${EXPECTED_TAG}")"
  ref="$(jq -c --arg ref "refs/tags/${EXPECTED_TAG}" 'add | map(select(.ref == $ref)) | if length == 0 then null elif length == 1 then .[0] else error("ambiguous tag") end' <<<"${ref}")"
  if [[ "${ref}" = "null" ]]; then printf 'absent\n'; return 0; fi
  type="$(jq -er '.object.type' <<<"${ref}")"
  sha="$(jq -er '.object.sha' <<<"${ref}")"
  while [[ "${type}" = "tag" ]]; do
    depth=$((depth+1))
    [[ "${depth}" -le 16 ]]
    [[ "${sha}" =~ ^[0-9a-f]{40}$ ]]
    object="$(gh api --method GET "repos/${GITHUB_REPOSITORY}/git/tags/${sha}")"
    type="$(jq -er '.object.type' <<<"${object}")"
    sha="$(jq -er '.object.sha' <<<"${object}")"
  done
  [[ "${type}" = "commit" ]]
  [[ "${sha}" =~ ^[0-9a-f]{40}$ ]]
  printf '%s\n' "${sha}"
}
revalidate() {
  local object
  object="$(gh api --method GET "repos/${GITHUB_REPOSITORY}/releases/${EXPECTED_RELEASE_ID}")"
  [[ "$(jq -er '.id | tostring' <<<"${object}")" = "${EXPECTED_RELEASE_ID}" ]]
  [[ "$(jq -er '.tag_name' <<<"${object}")" = "${EXPECTED_TAG}" ]]
  [[ "$(jq -er '.target_commitish' <<<"${object}")" = "${EXPECTED_SHA}" ]]
  local draft
  draft="$(jq -r '.draft' <<<"${object}")"
  [[ "${draft}" = "true" || "${draft}" = "false" ]]
  if [[ "${EXPECTED_DRAFT}" = "false" ]]; then [[ "${draft}" = "false" ]]; fi
  local tag_state
  tag_state="$(resolve_tag)"
  if [[ "${tag_state}" = "absent" ]]; then
    [[ "${draft}" = "true" ]]
    [[ "$(jq -er '.target_commitish' <<<"${object}")" = "${EXPECTED_SHA}" ]]
  else
    [[ "${tag_state}" = "${EXPECTED_SHA}" ]]
  fi
  printf '%s\n' "${draft}"
}
initial_draft="$(revalidate)"
[[ "${initial_draft}" = "${EXPECTED_DRAFT}" ]]
attached="$(gh api --method GET --paginate --slurp "repos/${GITHUB_REPOSITORY}/releases/${EXPECTED_RELEASE_ID}/assets")"
attached="$(jq -ce 'if type == "array" and all(.[]; type == "array") then add else error("invalid asset listing") end' <<<"${attached}")"
jq -e 'type == "array" and all(.[]; (.id | type) == "number" and .id > 0 and .id == (.id | floor) and (.name | type) == "string") and ([.[].name] | unique | length) == length' <<<"${attached}" >/dev/null
unknown="$(comm -23 <(jq -r '.[].name' <<<"${attached}" | LC_ALL=C sort) <(printf '%s\n' "${expected_names}"))"
[[ -z "${unknown}" ]]
if [[ "${initial_draft}" = "false" ]]; then
  [[ "$(jq -r '.[].name' <<<"${attached}" | LC_ALL=C sort)" = "${expected_names}" ]]
fi
expected_ids='{}'
while IFS=$'\t' read -r name size digest; do
  verify_local "${name}" "${size}" "${digest}"
  case "${name}" in *.json) file="evidence/${name}" ;; *) file="dist/${name}" ;; esac
  asset_id="$(jq -r --arg name "${name}" '.[] | select(.name == $name) | .id' <<<"${attached}")"
  if [[ -z "${asset_id}" ]]; then
    [[ "${initial_draft}" = "true" ]]
    [[ "$(revalidate)" = "true" ]]
    response="$(gh api --method POST -H 'Content-Type: application/octet-stream' --input "${file}" "https://uploads.github.com/repos/${GITHUB_REPOSITORY}/releases/${EXPECTED_RELEASE_ID}/assets?name=${name}")"
    [[ "$(jq -er '.name' <<<"${response}")" = "${name}" ]]
    asset_id="$(jq -er '.id | tostring' <<<"${response}")"
  fi
  [[ "${asset_id}" =~ ^[1-9][0-9]*$ ]]
  expected_ids="$(jq -c --arg name "${name}" --arg id "${asset_id}" '. + {($name):$id}' <<<"${expected_ids}")"
  readback="$(mktemp "${RUNNER_TEMP}/go-release-readback.XXXXXX")"
  gh api --method GET -H 'Accept: application/octet-stream' "repos/${GITHUB_REPOSITORY}/releases/assets/${asset_id}" > "${readback}"
  cmp -s "${file}" "${readback}"
  rm "${readback}"
done < <(jq -r '.[] | [.filename,.size,.sha256] | @tsv' <<<"${ADMITTED_ASSETS}")
verify_remote() {
  local remote_assets remote_ids name size digest file asset_id readback
  remote_assets="$(gh api --method GET --paginate --slurp "repos/${GITHUB_REPOSITORY}/releases/${EXPECTED_RELEASE_ID}/assets")"
  remote_assets="$(jq -ce 'if type == "array" and all(.[]; type == "array") then add else error("invalid asset listing") end' <<<"${remote_assets}")"
  [[ "$(jq -er '.[].name' <<<"${remote_assets}" | LC_ALL=C sort)" = "${expected_names}" ]]
  remote_ids="$(jq -cS 'map({key:.name,value:(.id | tostring)}) | from_entries' <<<"${remote_assets}")"
  [[ "${remote_ids}" = "$(jq -cS . <<<"${expected_ids}")" ]]
  while IFS=$'\t' read -r name size digest; do
    verify_local "${name}" "${size}" "${digest}"
    case "${name}" in *.json) file="evidence/${name}" ;; *) file="dist/${name}" ;; esac
    asset_id="$(jq -er --arg name "${name}" '.[$name]' <<<"${expected_ids}")"
    readback="$(mktemp "${RUNNER_TEMP}/go-release-readback.XXXXXX")"
    gh api --method GET -H 'Accept: application/octet-stream' "repos/${GITHUB_REPOSITORY}/releases/assets/${asset_id}" > "${readback}"
    cmp -s "${file}" "${readback}"
    rm "${readback}"
  done < <(jq -r '.[] | [.filename,.size,.sha256] | @tsv' <<<"${ADMITTED_ASSETS}")
}
[[ "$(revalidate)" = "${initial_draft}" ]]
verify_remote
if [[ "$(resolve_tag)" = "absent" ]]; then
  [[ "${initial_draft}" = "true" ]]
  gh api --method POST "repos/${GITHUB_REPOSITORY}/git/refs" \
    -f "ref=refs/tags/${EXPECTED_TAG}" -f "sha=${EXPECTED_SHA}" >/dev/null
fi
[[ "$(resolve_tag)" = "${EXPECTED_SHA}" ]]
if [[ "${initial_draft}" = "true" ]]; then
  verify_remote
  finalized="$(gh api --method PATCH "repos/${GITHUB_REPOSITORY}/releases/${EXPECTED_RELEASE_ID}" -F draft=false)"
  [[ "$(jq -er '.id | tostring' <<<"${finalized}")" = "${EXPECTED_RELEASE_ID}" ]]
  [[ "$(jq -er '.tag_name' <<<"${finalized}")" = "${EXPECTED_TAG}" ]]
  [[ "$(jq -r '.draft' <<<"${finalized}")" = "false" ]]
fi
[[ "$(revalidate)" = "false" ]]
verify_remote
echo 'Published the exact admitted Go artifacts and retained evidence.'
echo 'published=true' >> "${GITHUB_OUTPUT}"
